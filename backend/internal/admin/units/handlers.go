// Package units is /admin → Units (docs/04 "Admin", docs/05 §13, docs/12 §9; M6.3): provision from the station,
// allocate to a school, install on a bus, replace, return to stock, retire, send a command, and the unit's history
// (its platform_audit_log rows and recent commands; human decision 2026-12-18).
//
// Runs on the platform pool (sf_platform, BYPASSRLS) behind the admin passkey session: every query names the tenant.
package units

import (
	"context"
	"net/http"
	"net/netip"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/admin/adminauth"
)

// Paths (docs/04 "Admin").
const (
	PathUnits    = "/api/admin/units"
	PathUnit     = "/api/admin/units/{id}"
	PathAllocate = "/api/admin/units/{id}/allocate"
	PathInstall  = "/api/admin/units/{id}/install"
	PathReplace  = "/api/admin/units/{id}/replace"
	PathReturn   = "/api/admin/units/{id}/return"
	PathRetire   = "/api/admin/units/{id}/retire"
	PathCommands = "/api/admin/units/{id}/commands"
)

// Who may do what (human decision 2026-12-18). Superadmin always may (adminauth.Require); retire and FACTORY_RESET
// are superadmin only.
var (
	readers    = []string{adminauth.RoleSupport, adminauth.RoleBilling, adminauth.RoleInstaller}
	installers = []string{adminauth.RoleInstaller}
	commanders = []string{adminauth.RoleSupport, adminauth.RoleInstaller}
)

// Register adds the unit operations.
func Register(api huma.API) {
	tags := []string{"admin-units"}
	errs := []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
		http.StatusUnprocessableEntity}
	huma.Register(api, huma.Operation{
		OperationID: "units-list", Method: http.MethodGet, Path: PathUnits, Tags: tags,
		Summary: "Units, newest first (paged by before): school, bus, firmware, last seen",
		Errors:  errs[:2],
	}, list)
	huma.Register(api, huma.Operation{
		OperationID: "units-get", Method: http.MethodGet, Path: PathUnit, Tags: tags,
		Summary: "One unit: details, last status, history (audit) and the last 50 commands",
		Errors:  errs[:3],
	}, get)
	huma.Register(api, huma.Operation{
		OperationID: "units-provision", Method: http.MethodPost, Path: PathUnits, Tags: tags,
		Summary:       "Register a unit from the provisioning station into stock; the secret is stored only as argon2id",
		DefaultStatus: http.StatusCreated, Errors: errs,
	}, provision)
	huma.Register(api, huma.Operation{
		OperationID: "units-allocate", Method: http.MethodPost, Path: PathAllocate, Tags: tags,
		Summary: "A stock unit joins a school (allocated)", Errors: errs,
	}, allocate)
	huma.Register(api, huma.Operation{
		OperationID: "units-install", Method: http.MethodPost, Path: PathInstall, Tags: tags,
		Summary: "An allocated unit goes on a bus of its school that has no unit; the bus's open trips take it",
		Errors:  errs,
	}, install)
	huma.Register(api, huma.Operation{
		OperationID: "units-replace", Method: http.MethodPost, Path: PathReplace, Tags: tags,
		Summary: "Swap an installed unit for an allocated one of the same school; the old goes to repair, a running trip ends",
		Errors:  errs,
	}, replace)
	huma.Register(api, huma.Operation{
		OperationID: "units-return", Method: http.MethodPost, Path: PathReturn, Tags: tags,
		Summary: "An allocated or repaired unit back to stock with a new station secret (re-provisioned)",
		Errors:  errs,
	}, returnUnit)
	huma.Register(api, huma.Operation{
		OperationID: "units-retire", Method: http.MethodPost, Path: PathRetire, Tags: tags,
		Summary: "Retire a unit (final; connections refused); a running trip of its bus ends. Superadmin only",
		Errors:  errs,
	}, retire)
	huma.Register(api, huma.Operation{
		OperationID: "units-command", Method: http.MethodPost, Path: PathCommands, Tags: tags,
		Summary:       "Queue a command for the unit (sent while it is connected, expires after 24 h)",
		DefaultStatus: http.StatusCreated, Errors: errs,
	}, command)
}

// Unit is one unit as listed.
type Unit struct {
	ID         int64      `json:"id"`
	UID        string     `json:"uid"`
	HwRev      string     `json:"hw_rev"`
	IMEI       *string    `json:"imei"`
	ICCID      *string    `json:"iccid"`
	FwVersion  *string    `json:"fw_version"`
	FwChannel  string     `json:"fw_channel"`
	Status     string     `json:"status" enum:"stock,allocated,installed,repair,retired"`
	LastSeenAt *time.Time `json:"last_seen_at"`
	School     *Ref       `json:"school" doc:"label = the school's display name"`
	Bus        *Ref       `json:"bus" doc:"label = the bus label and registration"`
	Health     Health     `json:"health" doc:"from the unit's last status message (docs/13 §4, M8R.12)"`
}

// Health is what the unit's last status says (docs/13 §4). Absent fields are null (never reported, or a unit
// without the part: Rev R has no camera or GNSS).
type Health struct {
	Online      bool     `json:"online" doc:"the unit is connected now (any message counts, fixes or not)"`
	ReaderOK    *bool    `json:"reader_ok"`
	Antennas    *string  `json:"antennas" doc:"Rev R: one digit per antenna D, C1, C2, C3; 1 = answered its last check"`
	ModemOK     *bool    `json:"modem_ok"`
	ModemResets *int     `json:"modem_resets" doc:"modem resets since the unit booted"`
	CameraOK    *bool    `json:"camera_ok"`
	CSQ         *int     `json:"csq" doc:"signal quality 0–31"`
	RAT         *string  `json:"rat"`
	Problems    []string `json:"problems" doc:"reader, antenna D/C1/C2/C3, modem, camera: each part the status says is not ok"`
}

// Ref is a named row.
type Ref struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
}

// HistoryEntry is one audited change of the unit.
type HistoryEntry struct {
	At       time.Time `json:"at"`
	Actor    string    `json:"actor"`
	Action   string    `json:"action"`
	Summary  string    `json:"summary"`
	SchoolID *int64    `json:"school_id"`
}

// CommandRow is one command sent (or to be sent) to the unit.
type CommandRow struct {
	ID        int64      `json:"id"`
	Type      string     `json:"type"`
	Status    string     `json:"status" enum:"queued,sent,acked,failed,expired"`
	CreatedAt time.Time  `json:"created_at"`
	SentAt    *time.Time `json:"sent_at"`
	AckedAt   *time.Time `json:"acked_at"`
	Result    any        `json:"result" doc:"the unit's ack, as received"`
}

// UnitDetail is the unit page.
type UnitDetail struct {
	Unit
	AllocatedAt *time.Time     `json:"allocated_at"`
	InstalledAt *time.Time     `json:"installed_at"`
	CreatedAt   time.Time      `json:"created_at"`
	LastStatus  any            `json:"last_status" doc:"the unit's last status/birth message (docs/13 §4)"`
	History     []HistoryEntry `json:"history"`
	Commands    []CommandRow   `json:"commands"`
	SchoolBuses []SchoolBus    `json:"school_buses" doc:"the school's buses (allocated unit: where it can go)"`
	SpareUnits  []Ref          `json:"spare_units" doc:"the school's allocated units (installed unit: what can replace it)"`
}

// SchoolBus is a bus of the unit's school, with the unit already on it.
type SchoolBus struct {
	ID           int64   `json:"id"`
	Label        string  `json:"label"`
	InstalledUID *string `json:"installed_uid"`
}

type listIn struct {
	Before int64  `query:"before" minimum:"0" doc:"cursor from the previous page's next"`
	Status string `query:"status" enum:"stock,allocated,installed,repair,retired"`
	School int64  `query:"school" minimum:"0"`
	Q      string `query:"q" maxLength:"22" pattern:"^[A-Z0-9-]*$" doc:"start of the uid, IMEI or ICCID (uppercase)"`
	Limit  int32  `query:"limit" minimum:"1" maximum:"200" default:"200"`
}

type listOut struct {
	Body struct {
		Items []Unit `json:"items"`
		Next  *int64 `json:"next" doc:"null on the last page"`
	}
}

type idIn struct {
	ID int64 `path:"id" minimum:"1"`
}

type unitOut struct{ Body UnitDetail }

// Provision is the station's registration of a unit (docs/12 §9).
type Provision struct {
	UID    string  `json:"uid" pattern:"^SB-[0-9A-F]{6}$"`
	HwRev  string  `json:"hw_rev" pattern:"^[A-Z0-9]{1,4}$"`
	IMEI   *string `json:"imei,omitempty" pattern:"^[0-9]{15}$"`
	ICCID  *string `json:"iccid,omitempty" pattern:"^[0-9]{18,22}$"`
	Secret string  `json:"secret" pattern:"^[A-Za-z0-9_-]{32}$" doc:"the station's 32-character secret; stored only as argon2id, never returned"`
}

type provisionIn struct {
	Body Provision
	ip   *netip.Addr
}

func (in *provisionIn) Resolve(ctx huma.Context) []error { in.ip = adminauth.ClientIP(ctx); return nil }

type allocateIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body struct {
		SchoolID int64 `json:"school_id" minimum:"1"`
	}
	ip *netip.Addr
}

func (in *allocateIn) Resolve(ctx huma.Context) []error { in.ip = adminauth.ClientIP(ctx); return nil }

type installIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body struct {
		VehicleID int64 `json:"vehicle_id" minimum:"1"`
	}
	ip *netip.Addr
}

func (in *installIn) Resolve(ctx huma.Context) []error { in.ip = adminauth.ClientIP(ctx); return nil }

type replaceIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body struct {
		NewUnitID int64 `json:"new_unit_id" minimum:"1" doc:"an allocated unit of the same school"`
	}
	ip *netip.Addr
}

func (in *replaceIn) Resolve(ctx huma.Context) []error { in.ip = adminauth.ClientIP(ctx); return nil }

type returnIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body struct {
		Secret string `json:"secret" pattern:"^[A-Za-z0-9_-]{32}$" doc:"the new secret from re-provisioning"`
	}
	ip *netip.Addr
}

func (in *returnIn) Resolve(ctx huma.Context) []error { in.ip = adminauth.ClientIP(ctx); return nil }

type retireIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body struct {
		Reason string `json:"reason" minLength:"1" maxLength:"200"`
	}
	ip *netip.Addr
}

func (in *retireIn) Resolve(ctx huma.Context) []error { in.ip = adminauth.ClientIP(ctx); return nil }

// CommandIn is a command a Previa staff member sends.
type CommandIn struct {
	Type    string `json:"type" enum:"REBOOT,PING,BUZZER_TEST,REQUEST_STATUS,FACTORY_RESET"`
	Confirm bool   `json:"confirm,omitempty" doc:"required true for FACTORY_RESET (superadmin only)"`
}

type commandIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body CommandIn
	ip   *netip.Addr
}

func (in *commandIn) Resolve(ctx huma.Context) []error { in.ip = adminauth.ClientIP(ctx); return nil }

type commandOut struct {
	Body struct {
		ID int64 `json:"id"`
	}
}

func list(ctx context.Context, in *listIn) (*listOut, error) {
	if _, err := adminauth.Require(ctx, readers...); err != nil {
		return nil, err
	}
	items, next, err := listUnits(ctx, in)
	if err != nil {
		return nil, err
	}
	out := &listOut{}
	out.Body.Items, out.Body.Next = items, next
	return out, nil
}

func get(ctx context.Context, in *idIn) (*unitOut, error) {
	if _, err := adminauth.Require(ctx, readers...); err != nil {
		return nil, err
	}
	d, err := getUnit(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &unitOut{Body: *d}, nil
}

func provision(ctx context.Context, in *provisionIn) (*unitOut, error) {
	p, err := adminauth.Require(ctx, installers...)
	if err != nil {
		return nil, err
	}
	id, err := provisionUnit(ctx, p, in.ip, in.Body)
	if err != nil {
		return nil, err
	}
	return detail(ctx, id)
}

func allocate(ctx context.Context, in *allocateIn) (*unitOut, error) {
	p, err := adminauth.Require(ctx, installers...)
	if err != nil {
		return nil, err
	}
	if err := allocateUnit(ctx, p, in.ip, in.ID, in.Body.SchoolID); err != nil {
		return nil, err
	}
	return detail(ctx, in.ID)
}

func install(ctx context.Context, in *installIn) (*unitOut, error) {
	p, err := adminauth.Require(ctx, installers...)
	if err != nil {
		return nil, err
	}
	if err := installUnit(ctx, p, in.ip, in.ID, in.Body.VehicleID); err != nil {
		return nil, err
	}
	return detail(ctx, in.ID)
}

func replace(ctx context.Context, in *replaceIn) (*unitOut, error) {
	p, err := adminauth.Require(ctx, installers...)
	if err != nil {
		return nil, err
	}
	if err := replaceUnit(ctx, p, in.ip, in.ID, in.Body.NewUnitID); err != nil {
		return nil, err
	}
	return detail(ctx, in.Body.NewUnitID)
}

func returnUnit(ctx context.Context, in *returnIn) (*unitOut, error) {
	p, err := adminauth.Require(ctx, installers...)
	if err != nil {
		return nil, err
	}
	if err := returnToStock(ctx, p, in.ip, in.ID, in.Body.Secret); err != nil {
		return nil, err
	}
	return detail(ctx, in.ID)
}

func retire(ctx context.Context, in *retireIn) (*unitOut, error) {
	p, err := adminauth.Require(ctx) // superadmin only
	if err != nil {
		return nil, err
	}
	if err := retireUnit(ctx, p, in.ip, in.ID, in.Body.Reason); err != nil {
		return nil, err
	}
	return detail(ctx, in.ID)
}

func command(ctx context.Context, in *commandIn) (*commandOut, error) {
	var p *adminauth.Principal
	var err error
	if in.Body.Type == "FACTORY_RESET" {
		p, err = adminauth.Require(ctx) // superadmin only
	} else {
		p, err = adminauth.Require(ctx, commanders...)
	}
	if err != nil {
		return nil, err
	}
	id, err := sendCommand(ctx, p, in.ip, in.ID, in.Body)
	if err != nil {
		return nil, err
	}
	out := &commandOut{}
	out.Body.ID = id
	return out, nil
}
