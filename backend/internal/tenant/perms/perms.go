// Package perms is the school-side permission table (docs/05 §2). It has no dependencies: auth.Require checks it on
// every /school, /crew and /parent request, and GET /api/me returns Of for the portal's menu (only the API enforces).
package perms

import "slices"

// Permission code names (docs/05 §2).
const (
	Settings  = "settings"   // school settings, campuses, users, package view
	Transport = "transport"  // buses, routes, stops, students, cards, guardians
	Live      = "live"       // live board, alerts, absences, requests
	CrewTrips = "crew_trips" // own trips: start/end, inspection, manual mark, SOS, incidents
	Children  = "children"   // children's live bus, notifications, absence, requests
	Reports   = "reports"    // reports, audit
)

// Clients (sessions.client); the same strings as auth.Client*.
const (
	clientWeb    = "web"
	clientDriver = "driver_app"
	clientParent = "parent_app"
)

// byRole is docs/05 §2. Campus-scoped users get the same names; their campus scope narrows what they reach.
var byRole = map[string][]string{
	"owner":             {Settings, Transport, Live, Reports},
	"admin":             {Settings, Transport, Live, Reports},
	"transport_manager": {Transport, Live, Reports},
	"driver":            {CrewTrips},
	"attendant":         {CrewTrips},
	"parent":            {Children},
}

// clientFor: each permission is used from one client only, so a role signed in through another client gets
// nothing from that client's set.
var clientFor = map[string]string{
	Settings: clientWeb, Transport: clientWeb, Live: clientWeb, Reports: clientWeb,
	CrewTrips: clientDriver, Children: clientParent,
}

// Of returns what a role holds on a client, sorted (the /api/me list).
func Of(role, client string) []string {
	out := []string{}
	for _, perm := range byRole[role] {
		if clientFor[perm] == client {
			out = append(out, perm)
		}
	}
	slices.Sort(out)
	return out
}

// Has reports whether role, signed in on client, holds perm.
func Has(role, client, perm string) bool {
	return slices.Contains(byRole[role], perm) && clientFor[perm] == client
}
