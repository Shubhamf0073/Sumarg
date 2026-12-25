package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

const (
	retentionEvery = time.Hour
	retentionRetry = time.Minute
	// defaultRetentionDays is tenant_settings' default for both retentions (a school with no settings row yet).
	defaultRetentionDays = 30
	// minPartitionKeepDays is drop_old_position_partitions' floor (and position_retention_days' minimum).
	minPartitionKeepDays = 7
	filesBatch           = 500
)

// Retention applies docs/05 §9 (docs/07 §3) once when the worker starts and then hourly:
//   - positions partitions: yesterday … +7 days exist; days older than the longest school retention are dropped;
//   - per school: raw positions and unit events (card uids) older than its position_retention_days are deleted,
//     and its expired files (boarding photos past photo_retention_days) are removed from disk and marked deleted;
//   - unit_rejects (positions, card uids, held tap photos): kept no longer than the unit's school keeps them, and
//     dropped once the unit leaves that school.
type Retention struct {
	DB       InPlatform
	FilesDir string // FILES_DIR: storage keys are relative to it
	Log      *slog.Logger
	Clock    clock.Clock
}

// RetentionSchool is one school's retention, in days.
type RetentionSchool struct {
	TenantID     int64
	PositionDays int
	PhotoDays    int
}

// PartitionKeepDays is how many days of positions partitions are kept: the longest retention of any school (a
// school with a shorter one has its older rows deleted), never under the database function's floor.
func PartitionKeepDays(schools []RetentionSchool) int {
	keep := defaultRetentionDays
	if len(schools) > 0 {
		keep = 0
		for _, s := range schools {
			keep = max(keep, s.PositionDays)
		}
	}
	return max(keep, minPartitionKeepDays)
}

// RetentionCutoff is the instant before which a school's data of `days` retention is gone.
func RetentionCutoff(now time.Time, days int) time.Time {
	return now.Add(-time.Duration(days) * 24 * time.Hour)
}

// Run purges now and then every hour; a failed round is logged and retried in a minute.
func (w Retention) Run(ctx context.Context) error {
	for {
		wait := retentionEvery
		if err := w.Round(ctx); err != nil && ctx.Err() == nil {
			w.Log.ErrorContext(ctx, "retention round failed", slog.Any("error", err))
			wait = retentionRetry
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		}
	}
}

// retentionCounts is what one round removed (logged once).
type retentionCounts struct {
	partitions, positions, events, crewPositions, files, rejects int64
}

// Round is one retention pass: one statement per table for every school (each with its own cutoff), so the cost
// doesn't grow with the number of schools. Every step is tried; the first error is returned.
func (w Retention) Round(ctx context.Context) error {
	now := w.Clock.Now()
	var schools []RetentionSchool
	var c retentionCounts
	err := w.DB(ctx, func(tx pgx.Tx) error {
		q := platformq.New(tx)
		if err := q.EnsurePositionPartitions(ctx); err != nil {
			return fmt.Errorf("ensure partitions: %w", err)
		}
		rows, err := q.RetentionSchools(ctx)
		if err != nil {
			return fmt.Errorf("schools: %w", err)
		}
		for _, r := range rows {
			schools = append(schools, RetentionSchool{TenantID: r.TenantID, PositionDays: int(r.PositionDays),
				PhotoDays: int(r.PhotoDays)})
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("retention: %w", err)
	}
	var first error
	keep := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	// Drop whole days first, so the row deletes only scan the days between the shortest retention and the longest.
	keep(w.DB(ctx, func(tx pgx.Tx) error {
		n, err := platformq.New(tx).DropOldPositionPartitions(ctx, int32(PartitionKeepDays(schools))) //nolint:gosec // 7–90
		if err != nil {
			return fmt.Errorf("retention: drop partitions: %w", err)
		}
		c.partitions = int64(n)
		return nil
	}))
	if len(schools) > 0 {
		keep(w.purgeRows(ctx, schools, now, &c))
		keep(w.purgeFiles(ctx, schools, now, &c))
	}
	keep(w.DB(ctx, func(tx pgx.Tx) error {
		n, err := platformq.New(tx).PurgeUnitRejects(ctx, now)
		if err != nil {
			return fmt.Errorf("retention: unit rejects: %w", err)
		}
		c.rejects = n
		return nil
	}))
	if c != (retentionCounts{}) {
		w.Log.InfoContext(ctx, "retention", slog.Int64("partitions_dropped", c.partitions),
			slog.Int64("positions", c.positions), slog.Int64("unit_events", c.events),
			slog.Int64("trip_crew_positions", c.crewPositions), slog.Int64("files", c.files),
			slog.Int64("unit_rejects", c.rejects))
	}
	return first
}

// schoolCutoff is one school's row in the queries' jsonb_to_recordset.
type schoolCutoff struct {
	TenantID    int64     `json:"tenant_id"`
	Cutoff      time.Time `json:"cutoff"`
	PhotoCutoff time.Time `json:"photo_cutoff"`
}

// Cutoffs is each school's position and photo cutoff at now, and the latest position cutoff (the shortest
// retention's), which bounds the row deletes to the partitions older than it.
func Cutoffs(schools []RetentionSchool, now time.Time) (rows []schoolCutoff, latest time.Time) {
	rows = make([]schoolCutoff, len(schools))
	for i, s := range schools {
		rows[i] = schoolCutoff{TenantID: s.TenantID, Cutoff: RetentionCutoff(now, s.PositionDays),
			PhotoCutoff: RetentionCutoff(now, s.PhotoDays)}
		if rows[i].Cutoff.After(latest) {
			latest = rows[i].Cutoff
		}
	}
	return rows, latest
}

// purgeRows deletes every school's raw positions and unit events older than its own retention, in one transaction.
func (w Retention) purgeRows(ctx context.Context, schools []RetentionSchool, now time.Time, c *retentionCounts) error {
	rows, latest := Cutoffs(schools, now)
	b, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	err = w.DB(ctx, func(tx pgx.Tx) error {
		q := platformq.New(tx)
		n, err := q.PurgePositions(ctx, b, latest)
		if err != nil {
			return fmt.Errorf("positions: %w", err)
		}
		e, err := q.PurgeUnitEvents(ctx, b, latest)
		if err != nil {
			return fmt.Errorf("unit events: %w", err)
		}
		cp, err := q.PurgeTripCrewPositions(ctx, b, latest)
		if err != nil {
			return fmt.Errorf("trip crew positions: %w", err)
		}
		c.positions, c.events, c.crewPositions = n, e, cp
		return nil
	})
	if err != nil {
		return fmt.Errorf("retention: %w", err)
	}
	return nil
}

// openFiles opens FILES_DIR as a root, so a storage key can never reach outside it. No directory (nil, nil) = no
// files on disk (local dev before the first photo): expired rows are only marked deleted. Any other failure is an
// error, and no file row is marked until the directory opens.
func (w Retention) openFiles() (*os.Root, error) {
	if w.FilesDir == "" {
		return nil, errors.New("retention: FILES_DIR not set")
	}
	root, err := os.OpenRoot(w.FilesDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("retention: files directory: %w", err)
	}
	return root, nil
}

// purgeFiles removes expired files a page at a time: the bytes first, then the row is marked deleted (a crash
// between the two leaves the row, and the next round finds the file already gone). A file that can't be removed
// keeps its row unmarked and is tried again next round; the pages move on past it. Nothing is removed while
// FILES_DIR can't be opened.
func (w Retention) purgeFiles(ctx context.Context, schools []RetentionSchool, now time.Time,
	c *retentionCounts) error {
	root, err := w.openFiles()
	if err != nil {
		return err
	}
	if root != nil {
		defer root.Close() //nolint:errcheck // nothing written through the handle itself
	}
	rows, _ := Cutoffs(schools, now)
	sb, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	type fileRef struct {
		TenantID int64 `json:"tenant_id"`
		ID       int64 `json:"id"`
	}
	var after int64
	for ctx.Err() == nil {
		var page []platformq.ExpiredFilesRow
		if err := w.DB(ctx, func(tx pgx.Tx) error {
			var err error
			page, err = platformq.New(tx).ExpiredFiles(ctx, sb, after, now, filesBatch)
			return err
		}); err != nil {
			return fmt.Errorf("retention: expired files: %w", err)
		}
		gone := make([]fileRef, 0, len(page))
		for _, r := range page {
			after = r.ID
			if err := removeFile(root, r.StorageKey); err != nil {
				w.Log.ErrorContext(ctx, "retention: file not removed", slog.Int64("tenant_id", r.TenantID),
					slog.Int64("file_id", r.ID), slog.Any("error", err))
				continue
			}
			gone = append(gone, fileRef{TenantID: r.TenantID, ID: r.ID})
		}
		if len(gone) > 0 {
			gb, err := json.Marshal(gone)
			if err != nil {
				return err
			}
			if err := w.DB(ctx, func(tx pgx.Tx) error {
				n, err := platformq.New(tx).MarkFilesDeleted(ctx, now, gb)
				c.files += n
				return err
			}); err != nil {
				return fmt.Errorf("retention: mark files deleted: %w", err)
			}
		}
		if len(page) < filesBatch {
			return nil
		}
	}
	return nil
}

// removeFile deletes a storage key under root; already gone is fine. A nil root means no files directory.
func removeFile(root *os.Root, key string) error {
	if root == nil {
		return nil
	}
	if !filepath.IsLocal(filepath.FromSlash(key)) {
		return fmt.Errorf("storage key %q is not a local path", key)
	}
	if err := root.Remove(filepath.FromSlash(key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
