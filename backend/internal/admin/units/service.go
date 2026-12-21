package units

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/admin/adminauth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/locks"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/devicesecret"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

// commandTTL: an admin command not delivered within this is expired, never sent late (human decision 2026-12-18).
const commandTTL = 24 * time.Hour

var (
	errNotFound   = httpx.NewError(http.StatusNotFound, "not_found", "No such unit.")
	errSchool     = httpx.NewError(http.StatusNotFound, "not_found", "No such school.")
	errVehicle    = httpx.NewError(http.StatusNotFound, "not_found", "No such bus in the unit's school.")
	errNewUnit    = httpx.NewError(http.StatusNotFound, "not_found", "No such replacement unit.")
	errDuplicate  = httpx.NewError(http.StatusConflict, "duplicate", "A unit with that uid, IMEI or ICCID is already registered.")
	errBusHasUnit = httpx.NewError(http.StatusConflict, "bus_has_unit",
		"That bus already has a unit installed. Use replace.")
	errConfirm = httpx.NewError(http.StatusUnprocessableEntity, "confirm_required",
		"A factory reset wipes the unit's journal. Confirm it.")
)

// errState is the 409 for a move the unit's status doesn't allow ("a stock unit can't be installed").
func errState(status, action string) error {
	return httpx.NewError(http.StatusConflict, "unit_state", "A "+status+" unit can't be "+action+".")
}

// hashSem keeps Argon2 (19 MiB, ~50 ms each) to two at a time (.claude/rules/backend.md).
var hashSem = make(chan struct{}, 2)

func hashSecret(ctx context.Context, secret string) (string, error) {
	select {
	case hashSem <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-hashSem }()
	h, err := devicesecret.Hash(secret)
	if err != nil {
		return "", fmt.Errorf("units: hash secret: %w", err)
	}
	return h, nil
}

// audit records a unit change (entity 'unit'). Never put the secret or its hash in changes.
func audit(ctx context.Context, q *platformq.Queries, p *adminauth.Principal, ip *netip.Addr, tenant *int64,
	unitID int64, action, summary string, changes map[string]any) error {
	var raw []byte
	if changes != nil {
		var err error
		if raw, err = json.Marshal(changes); err != nil {
			return fmt.Errorf("units: audit changes: %w", err)
		}
	}
	rid := httpx.RequestID(ctx)
	return q.AdminAuditUnit(ctx, platformq.AdminAuditUnitParams{PlatformUserID: &p.UserID, ActorName: p.Name,
		Action: action, TenantID: tenant, UnitID: &unitID, Summary: summary, Changes: raw, Ip: ip, RequestID: &rid})
}

func lock(ctx context.Context, q *platformq.Queries, id int64, missing error) (platformq.AdminLockUnitRow, error) {
	u, err := q.AdminLockUnit(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, missing
	}
	return u, err
}

func ref(id *int64, label *string) *Ref {
	if id == nil {
		return nil
	}
	r := &Ref{ID: *id}
	if label != nil {
		r.Label = *label
	}
	return r
}

func busLabel(bus, reg *string) *string {
	if bus == nil {
		return nil
	}
	s := *bus
	if reg != nil {
		s += " · " + *reg
	}
	return &s
}

func rawJSON(b []byte) (any, error) {
	if len(b) == 0 {
		return nil, nil
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("units: json: %w", err)
	}
	return v, nil
}

func listUnits(ctx context.Context, in *listIn) ([]Unit, *int64, error) {
	read, err := adminauth.PlatformReadOnly(ctx)
	if err != nil {
		return nil, nil, err
	}
	arg := platformq.AdminListUnitsParams{Lim: in.Limit + 1}
	if in.Before > 0 {
		arg.Before = &in.Before
	}
	if in.Status != "" {
		arg.Status = &in.Status
	}
	if in.School > 0 {
		arg.TenantID = &in.School
	}
	if in.Q != "" {
		arg.Q = &in.Q
	}
	var items []Unit
	err = read(ctx, func(tx pgx.Tx) error {
		rows, err := platformq.New(tx).AdminListUnits(ctx, arg)
		if err != nil {
			return err
		}
		items = make([]Unit, 0, len(rows))
		for _, r := range rows {
			items = append(items, Unit{ID: r.ID, UID: r.Uid, HwRev: r.HwRev, IMEI: r.Imei, ICCID: r.Iccid,
				FwVersion: r.FwVersion, FwChannel: r.FwChannel, Status: r.Status, LastSeenAt: r.LastSeenAt,
				School: ref(r.TenantID, r.School), Bus: ref(r.VehicleID, busLabel(r.Bus, r.RegNo)),
				Health: health(r.LastStatus)})
		}
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("units: list: %w", err)
	}
	var next *int64
	if len(items) > int(in.Limit) {
		items = items[:in.Limit]
		n := items[in.Limit-1].ID
		next = &n
	}
	return items, next, nil
}

func getUnit(ctx context.Context, id int64) (*UnitDetail, error) {
	read, err := adminauth.PlatformReadOnly(ctx)
	if err != nil {
		return nil, err
	}
	var d UnitDetail
	err = read(ctx, func(tx pgx.Tx) error {
		q := platformq.New(tx)
		r, err := q.AdminGetUnit(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		d = UnitDetail{Unit: Unit{ID: r.ID, UID: r.Uid, HwRev: r.HwRev, IMEI: r.Imei, ICCID: r.Iccid,
			FwVersion: r.FwVersion, FwChannel: r.FwChannel, Status: r.Status, LastSeenAt: r.LastSeenAt,
			School: ref(r.TenantID, r.School), Bus: ref(r.VehicleID, busLabel(r.Bus, r.RegNo)),
			Health: health(r.LastStatus)},
			AllocatedAt: r.AllocatedAt, InstalledAt: r.InstalledAt, CreatedAt: r.CreatedAt}
		if d.LastStatus, err = rawJSON(r.LastStatus); err != nil {
			return err
		}
		hist, err := q.AdminUnitHistory(ctx, &id)
		if err != nil {
			return err
		}
		d.History = make([]HistoryEntry, 0, len(hist))
		for _, h := range hist {
			d.History = append(d.History, HistoryEntry{At: h.At, Actor: h.ActorName, Action: h.Action,
				Summary: h.Summary, SchoolID: h.TenantID})
		}
		d.SchoolBuses, d.SpareUnits = []SchoolBus{}, []Ref{}
		if r.TenantID != nil && r.Status == "allocated" {
			buses, err := q.AdminSchoolBuses(ctx, *r.TenantID)
			if err != nil {
				return err
			}
			for _, b := range buses {
				d.SchoolBuses = append(d.SchoolBuses, SchoolBus{ID: b.ID, Label: b.Label + " · " + b.RegNo,
					InstalledUID: b.InstalledUid})
			}
		}
		if r.TenantID != nil && r.Status == "installed" {
			spares, err := q.AdminSpareUnits(ctx, r.TenantID)
			if err != nil {
				return err
			}
			for _, sp := range spares {
				d.SpareUnits = append(d.SpareUnits, Ref{ID: sp.ID, Label: sp.Uid})
			}
		}
		cmds, err := q.AdminUnitCommands(ctx, id)
		if err != nil {
			return err
		}
		d.Commands = make([]CommandRow, 0, len(cmds))
		for _, c := range cmds {
			row := CommandRow{ID: c.ID, Type: c.Type, Status: c.Status, CreatedAt: c.CreatedAt, SentAt: c.SentAt,
				AckedAt: c.AckedAt}
			if row.Result, err = rawJSON(c.Result); err != nil {
				return err
			}
			d.Commands = append(d.Commands, row)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func detail(ctx context.Context, id int64) (*unitOut, error) {
	d, err := getUnit(ctx, id)
	if err != nil {
		return nil, err
	}
	return &unitOut{Body: *d}, nil
}

// write runs fn in one platform transaction.
func write(ctx context.Context, fn func(q *platformq.Queries) error) error {
	inPlatform, err := adminauth.Platform(ctx)
	if err != nil {
		return err
	}
	return inPlatform(ctx, func(tx pgx.Tx) error { return fn(platformq.New(tx)) })
}

func provisionUnit(ctx context.Context, p *adminauth.Principal, ip *netip.Addr, in Provision) (int64, error) {
	hash, err := hashSecret(ctx, in.Secret)
	if err != nil {
		return 0, err
	}
	var id int64
	err = write(ctx, func(q *platformq.Queries) error {
		var err error
		id, err = q.AdminProvisionUnit(ctx, platformq.AdminProvisionUnitParams{Uid: in.UID, HwRev: in.HwRev,
			Imei: in.IMEI, Iccid: in.ICCID, SecretHash: hash})
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			return errDuplicate
		}
		if err != nil {
			return err
		}
		return audit(ctx, q, p, ip, nil, id, "unit.provisioned", "Provisioned "+in.UID+" (hw "+in.HwRev+")",
			map[string]any{"uid": in.UID, "hw_rev": in.HwRev, "imei": in.IMEI, "iccid": in.ICCID})
	})
	return id, err
}

func allocateUnit(ctx context.Context, p *adminauth.Principal, ip *netip.Addr, id, school int64) error {
	return write(ctx, func(q *platformq.Queries) error {
		u, err := lock(ctx, q, id, errNotFound)
		if err != nil {
			return err
		}
		if _, err := q.AdminSchoolExists(ctx, school); errors.Is(err, pgx.ErrNoRows) {
			return errSchool
		} else if err != nil {
			return err
		}
		if n, err := q.AdminAllocateUnit(ctx, &school, id); err != nil {
			return err
		} else if n == 0 {
			return errState(u.Status, "allocated")
		}
		return audit(ctx, q, p, ip, &school, id, "unit.allocated", "Allocated "+u.Uid+" to a school",
			map[string]any{"school_id": school})
	})
}

func installUnit(ctx context.Context, p *adminauth.Principal, ip *netip.Addr, id, vehicle int64) error {
	return write(ctx, func(q *platformq.Queries) error {
		u, err := lock(ctx, q, id, errNotFound)
		if err != nil {
			return err
		}
		if u.Status != "allocated" || u.TenantID == nil {
			return errState(u.Status, "installed")
		}
		tenant := *u.TenantID
		if _, err := q.AdminSchoolVehicle(ctx, tenant, vehicle); errors.Is(err, pgx.ErrNoRows) {
			return errVehicle
		} else if err != nil {
			return err
		}
		if err := q.LockBusTripsPlatform(ctx, locks.BusTrips(vehicle)); err != nil {
			return err
		}
		if _, err := q.AdminInstalledOnVehicle(ctx, &tenant, &vehicle); err == nil {
			return errBusHasUnit
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if n, err := q.AdminInstallUnit(ctx, &vehicle, id, &tenant); err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "23505" { // bus_units_one_per_vehicle: a racing install
				return errBusHasUnit
			}
			return err
		} else if n == 0 {
			return errState(u.Status, "installed")
		}
		trips, err := q.AdminMoveBusTrips(ctx, &id, tenant, vehicle)
		if err != nil {
			return err
		}
		return audit(ctx, q, p, ip, &tenant, id, "unit.installed", "Installed "+u.Uid+" on a bus",
			map[string]any{"vehicle_id": vehicle, "trips_moved": trips})
	})
}

// endRunningTrip closes the bus's running trip (ended_by admin): the unit that would end it is leaving the bus
// (docs/05 §13). It returns the trip id, or nil if none was running.
func endRunningTrip(ctx context.Context, q *platformq.Queries, tenant, vehicle int64) (*int64, error) {
	trip, err := q.AdminRunningTripOfBus(ctx, tenant, vehicle)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, err := q.AdminEndTrip(ctx, tenant, trip); err != nil {
		return nil, err
	}
	if err := q.NotifyTripsPlatform(ctx); err != nil {
		return nil, err
	}
	return &trip, nil
}

func replaceUnit(ctx context.Context, p *adminauth.Principal, ip *netip.Addr, oldID, newID int64) error {
	if oldID == newID {
		return errState("installed", "replaced by itself")
	}
	return write(ctx, func(q *platformq.Queries) error {
		// Lock both units in id order, so two replaces can't deadlock.
		first, second := oldID, newID
		if second < first {
			first, second = second, first
		}
		a, err := lock(ctx, q, first, errNotFound)
		if err != nil {
			return err
		}
		b, err := lock(ctx, q, second, errNotFound)
		if err != nil {
			return err
		}
		old, nu := a, b
		if old.ID != oldID {
			old, nu = b, a
		}
		if old.Status != "installed" || old.TenantID == nil || old.VehicleID == nil {
			return errState(old.Status, "replaced")
		}
		tenant, vehicle := *old.TenantID, *old.VehicleID
		if nu.Status != "allocated" || nu.TenantID == nil || *nu.TenantID != tenant {
			if nu.TenantID == nil || *nu.TenantID != tenant {
				return errNewUnit // another school's unit doesn't exist for this bus
			}
			return errState(nu.Status, "installed")
		}
		if err := q.LockBusTripsPlatform(ctx, locks.BusTrips(vehicle)); err != nil {
			return err
		}
		ended, err := endRunningTrip(ctx, q, tenant, vehicle)
		if err != nil {
			return err
		}
		if _, err := q.AdminUnitToRepair(ctx, oldID); err != nil {
			return err
		}
		if _, err := q.AdminExpireUnitCommands(ctx, oldID); err != nil {
			return err
		}
		if n, err := q.AdminInstallUnit(ctx, &vehicle, newID, &tenant); err != nil {
			return err
		} else if n == 0 {
			return errState(nu.Status, "installed")
		}
		trips, err := q.AdminMoveBusTrips(ctx, &newID, tenant, vehicle)
		if err != nil {
			return err
		}
		changes := map[string]any{"vehicle_id": vehicle, "old_unit": old.Uid, "new_unit": nu.Uid,
			"trips_moved": trips, "trip_ended": ended}
		if err := audit(ctx, q, p, ip, &tenant, oldID, "unit.replaced", "Replaced by "+nu.Uid+"; sent to repair",
			changes); err != nil {
			return err
		}
		return audit(ctx, q, p, ip, &tenant, newID, "unit.installed", "Installed "+nu.Uid+" in place of "+old.Uid,
			changes)
	})
}

func returnToStock(ctx context.Context, p *adminauth.Principal, ip *netip.Addr, id int64, secret string) error {
	hash, err := hashSecret(ctx, secret)
	if err != nil {
		return err
	}
	return write(ctx, func(q *platformq.Queries) error {
		u, err := lock(ctx, q, id, errNotFound)
		if err != nil {
			return err
		}
		if n, err := q.AdminReturnUnit(ctx, hash, id); err != nil {
			return err
		} else if n == 0 {
			return errState(u.Status, "returned to stock")
		}
		if _, err := q.AdminExpireUnitCommands(ctx, id); err != nil {
			return err
		}
		return audit(ctx, q, p, ip, u.TenantID, id, "unit.returned",
			"Returned "+u.Uid+" to stock (re-provisioned, new secret)", map[string]any{"from": u.Status})
	})
}

func retireUnit(ctx context.Context, p *adminauth.Principal, ip *netip.Addr, id int64, reason string) error {
	return write(ctx, func(q *platformq.Queries) error {
		u, err := lock(ctx, q, id, errNotFound)
		if err != nil {
			return err
		}
		if u.Status == "retired" {
			return errState(u.Status, "retired")
		}
		var ended *int64
		var trips int64
		if u.Status == "installed" && u.TenantID != nil && u.VehicleID != nil {
			tenant, vehicle := *u.TenantID, *u.VehicleID
			if err := q.LockBusTripsPlatform(ctx, locks.BusTrips(vehicle)); err != nil {
				return err
			}
			if ended, err = endRunningTrip(ctx, q, tenant, vehicle); err != nil {
				return err
			}
			if trips, err = q.AdminMoveBusTrips(ctx, nil, tenant, vehicle); err != nil {
				return err
			}
		}
		if _, err := q.AdminRetireUnit(ctx, id); err != nil {
			return err
		}
		if _, err := q.AdminExpireUnitCommands(ctx, id); err != nil {
			return err
		}
		return audit(ctx, q, p, ip, u.TenantID, id, "unit.retired", "Retired "+u.Uid+": "+reason,
			map[string]any{"from": u.Status, "reason": reason, "trip_ended": ended, "trips_without_unit": trips})
	})
}

func sendCommand(ctx context.Context, p *adminauth.Principal, ip *netip.Addr, id int64, in CommandIn) (int64, error) {
	if in.Type == "FACTORY_RESET" && !in.Confirm {
		return 0, errConfirm
	}
	inPlatform, err := adminauth.Platform(ctx)
	if err != nil {
		return 0, err
	}
	var cmdID int64
	err = inPlatform(ctx, func(tx pgx.Tx) error {
		q := platformq.New(tx)
		u, err := lock(ctx, q, id, errNotFound)
		if err != nil {
			return err
		}
		if u.Status == "retired" {
			return errState(u.Status, "sent a command")
		}
		now, err := q.AdminNow(ctx)
		if err != nil {
			return err
		}
		var payload any
		if in.Type == "FACTORY_RESET" {
			payload = map[string]bool{"confirm": true}
		}
		if cmdID, err = ingest.EnqueueCommand(ctx, tx, id, in.Type, payload, now, now.Add(commandTTL),
			&p.UserID); err != nil {
			return err
		}
		return audit(ctx, q, p, ip, u.TenantID, id, "unit.command", "Sent "+in.Type+" to "+u.Uid,
			map[string]any{"type": in.Type, "command_id": cmdID})
	})
	return cmdID, err
}

// antennaNames are the Rev R antennas in status.rdr.ant's order (docs/13 §4).
var antennaNames = [...]string{"D", "C1", "C2", "C3"}

// health reads the unit's last status document (bus_units.last_status). Unreadable or absent → offline, nothing
// known: ingest validated it against the schema, so that is a unit that never sent one.
func health(raw []byte) Health {
	h := Health{Problems: []string{}}
	var st struct {
		Online bool    `json:"online"`
		CSQ    *int    `json:"csq"`
		RAT    *string `json:"rat"`
		Rdr    *struct {
			OK  *bool   `json:"ok"`
			Ant *string `json:"ant"`
		} `json:"rdr"`
		Mdm *struct {
			OK  *bool `json:"ok"`
			Rst *int  `json:"rst"`
		} `json:"mdm"`
		Cam *struct {
			OK *bool `json:"ok"`
		} `json:"cam"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &st) != nil {
		return h
	}
	h.Online, h.CSQ, h.RAT = st.Online, st.CSQ, st.RAT
	if st.Rdr != nil {
		h.ReaderOK, h.Antennas = st.Rdr.OK, st.Rdr.Ant
		if h.ReaderOK != nil && !*h.ReaderOK {
			h.Problems = append(h.Problems, "reader")
		}
		if h.Antennas != nil {
			for i, c := range *h.Antennas {
				if c == '0' && i < len(antennaNames) {
					h.Problems = append(h.Problems, "antenna "+antennaNames[i])
				}
			}
		}
	}
	if st.Mdm != nil {
		h.ModemOK, h.ModemResets = st.Mdm.OK, st.Mdm.Rst
		if h.ModemOK != nil && !*h.ModemOK {
			h.Problems = append(h.Problems, "modem")
		}
	}
	if st.Cam != nil {
		h.CameraOK = st.Cam.OK
		if h.CameraOK != nil && !*h.CameraOK {
			h.Problems = append(h.Problems, "camera")
		}
	}
	return h
}
