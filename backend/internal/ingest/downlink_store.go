package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
)

// DBDownlink is the DownlinkStore on the platform pool: five set-based reads per tick for every unit's config (no
// per-unit queries), one write per changed config.
type DBDownlink struct{ DB InPlatform }

func (s DBDownlink) LoadConfigs(ctx context.Context, now time.Time) ([]UnitConfigInput, error) {
	var out []UnitConfigInput
	err := s.DB(ctx, func(tx pgx.Tx) error {
		q := platformq.New(tx)
		units, err := q.ConfigUnits(ctx)
		if err != nil {
			return err
		}
		routes, err := q.ConfigRoutes(ctx)
		if err != nil {
			return err
		}
		stops, err := q.ConfigStops(ctx)
		if err != nil {
			return err
		}
		cards, err := q.ConfigRosterCards(ctx)
		if err != nil {
			return err
		}
		trips, err := q.ConfigTrips(ctx)
		if err != nil {
			return err
		}
		routeTrips, err := q.ConfigRouteTrips(ctx, pgtype.Date{Time: serviceDate(now), Valid: true})
		if err != nil {
			return err
		}
		routeTrip := make(map[int64]int64, len(routeTrips))
		for _, t := range routeTrips {
			routeTrip[t.RouteID] = t.ID
		}
		geo := map[int64][][3]float64{}
		for _, st := range stops {
			geo[st.RouteID] = append(geo[st.RouteID], [3]float64{st.Lat, st.Lon, float64(st.RadiusM)})
		}
		byUnitRoutes := map[int64][]ConfigRouteInput{}
		for _, r := range routes {
			byUnitRoutes[r.UnitID] = append(byUnitRoutes[r.UnitID], ConfigRouteInput{ID: r.ID, Code: r.Code,
				Dir: r.Direction, Start: hhmm(r.PlannedStart), Trip: routeTrip[r.ID], Stops: geo[r.ID]})
		}
		byUnitCards := map[int64][]RosterCard{}
		for _, c := range cards {
			byUnitCards[c.UnitID] = append(byUnitCards[c.UnitID], RosterCard{UID: c.Uid, Name: c.Name})
		}
		byUnitTrip := map[int64]*protocol.ConfigTrip{}
		for _, t := range trips {
			byUnitTrip[t.UnitID] = &protocol.ConfigTrip{ID: t.ID, Route: t.RouteID}
		}
		out = make([]UnitConfigInput, 0, len(units))
		for _, u := range units {
			out = append(out, UnitConfigInput{UnitID: u.ID, UID: u.Uid, TenantID: u.TenantID,
				TenantCode: u.TenantCode, VehicleID: u.VehicleID, Status: u.Status, CfgVer: u.CfgVer,
				CfgHash: u.CfgHash, SpeedKmh: int(u.SpeedLimitKmph), PhotoOnTap: u.PhotoOnTap,
				RosterVer: u.RosterVer, Routes: byUnitRoutes[u.ID], Cards: byUnitCards[u.ID],
				Trip: byUnitTrip[u.ID]})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("load unit configs: %w", err)
	}
	return out, nil
}

// hhmm renders a route's planned_start as config.routes[].start.
func hhmm(t pgtype.Time) string {
	m := t.Microseconds / int64(time.Minute/time.Microsecond)
	return fmt.Sprintf("%02d:%02d", m/60%24, m%60)
}

func (s DBDownlink) SetConfigVersion(ctx context.Context, in UnitConfigInput, hash []byte) (int32, error) {
	ver := in.CfgVer
	err := s.DB(ctx, func(tx pgx.Tx) error {
		v, err := platformq.New(tx).SetUnitConfig(ctx, hash, in.UnitID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // already stored with this hash
		}
		ver = v
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("set unit config: %w", err)
	}
	return ver, nil
}

func (s DBDownlink) ExpireCommands(ctx context.Context, now time.Time) (int64, error) {
	var n int64
	err := s.DB(ctx, func(tx pgx.Tx) error {
		var err error
		n, err = platformq.New(tx).ExpireUnitCommands(ctx, now.Unix())
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("expire unit commands: %w", err)
	}
	return n, nil
}

func (s DBDownlink) QueuedCommands(ctx context.Context, unitIDs []int64) ([]QueuedCommand, error) {
	var out []QueuedCommand
	err := s.DB(ctx, func(tx pgx.Tx) error {
		rows, err := platformq.New(tx).QueuedUnitCommands(ctx, unitIDs)
		if err != nil {
			return err
		}
		for _, r := range rows {
			out = append(out, QueuedCommand{ID: r.ID, UnitID: r.UnitID, Cmd: r.Cmd})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("queued unit commands: %w", err)
	}
	return out, nil
}

func (s DBDownlink) MarkCommandSent(ctx context.Context, id int64, at time.Time) error {
	err := s.DB(ctx, func(tx pgx.Tx) error { return platformq.New(tx).MarkUnitCommandSent(ctx, at, id) })
	if err != nil {
		return fmt.Errorf("mark unit command sent: %w", err)
	}
	return nil
}

// Command limits for EnqueueCommand.
const maxCommandTTL = 7 * 24 * time.Hour

// ErrBadCommand: EnqueueCommand refused the command (schema, or exp not within (now, now+7 days]).
var ErrBadCommand = errors.New("ingest: invalid unit command")

// EnqueueCommand queues a command.v1 for a unit in the caller's platform transaction (admin, trips: M4.2). It is sent
// while the unit is connected and expires at exp, never delivered late. p is the command's payload (nil = none).
func EnqueueCommand(ctx context.Context, tx pgx.Tx, unitID int64, typ string, p any, now, exp time.Time,
	createdBy *int64) (int64, error) {
	if !exp.After(now) || exp.Sub(now) > maxCommandTTL {
		return 0, fmt.Errorf("%w: exp", ErrBadCommand)
	}
	cmd := protocol.Command{V: 1, Type: typ, Exp: exp.Unix()}
	if p != nil {
		raw, err := json.Marshal(p)
		if err != nil {
			return 0, fmt.Errorf("%w: %w", ErrBadCommand, err)
		}
		cmd.P = raw
	}
	body, err := json.Marshal(cmd)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrBadCommand, err)
	}
	if err := checkCommand(body); err != nil {
		return 0, err
	}
	id, err := platformq.New(tx).EnqueueUnitCommand(ctx, unitID, body, createdBy)
	if err != nil {
		return 0, fmt.Errorf("enqueue unit command: %w", err)
	}
	return id, nil
}

// checkCommand validates a stored command (no id yet) as it will be sent.
func checkCommand(body []byte) error {
	full, err := withCommandID(body, 1)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrBadCommand, err)
	}
	if err := protocol.Validate("command", full); err != nil {
		return fmt.Errorf("%w at %q", ErrBadCommand, protocol.Where(err))
	}
	return nil
}

// AckCommand records the ack on the unit's own open command (unit_commands is platform-only; the unit comes from the
// connection, never from the ack).
func (s DBPipeline) AckCommand(ctx context.Context, u Unit, id int64, ok bool, result []byte, at time.Time) (bool,
	error) {
	var n int64
	err := s.DB(ctx, func(tx pgx.Tx) error {
		var err error
		n, err = platformq.New(tx).AckUnitCommand(ctx, platformq.AckUnitCommandParams{Ok: ok, AckedAt: at,
			Result: result, ID: id, UnitID: u.ID})
		return err
	})
	if err != nil {
		return false, fmt.Errorf("ack unit command: %w", err)
	}
	return n == 1, nil
}
