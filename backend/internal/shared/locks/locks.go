// Package locks names the transaction advisory locks the api (sf_app) and ingest/worker (platform pool) share, so
// both sides of one rule take the same key. Key spaces: 1 = a student's boardings (ingest TAP, manual marks), 2 = the
// trips of one bus (starts from the driver app and from the unit).
package locks

// SpaceBusTrips is the key space of BusTrips.
const SpaceBusTrips = 2

// BusTrips is the lock key of a bus's trips (int4 space; a collision only serialises two buses' starts).
func BusTrips(vehicleID int64) int32 { return int32(vehicleID % 2147483647) }
