// Package locks names the transaction advisory locks the api (sf_app) and ingest/worker (platform pool) share, so
// both sides of one rule take the same key. Key spaces: 1 = a student's boardings (ingest TAP, manual marks), 2 = the
// trips of one bus (starts from the driver app and from the unit), 3 = the left_on_bus alerts of one bus (ingest),
// 4 = a school's not_on_bus judgment and clearance (ingest, manual marks). Strict lock order: 1 < 2 < 3 < 4.
package locks

// SpaceBusTrips is the key space of BusTrips.
const SpaceBusTrips = 2

// BusTrips is the lock key of a bus's trips (int4 space; a collision only serialises two buses' starts).
func BusTrips(vehicleID int64) int32 { return int32(vehicleID % 2147483647) }

// SpaceStudentBoardings is the key space of StudentBoardings.
const SpaceStudentBoardings = 1

// StudentBoardings is the lock key of a student's board/alight decisions (int4 space; a collision only serialises two
// students' marks). Ingest's TAP and the driver app's manual mark take it before reading the last boarding.
func StudentBoardings(studentID int64) int32 { return int32(studentID % 2147483647) }

// MinRideS is the shortest ride the server accepts (docs/05 §3): a tap or manual mark within this of the student's
// last boarding on the trip is a duplicate, not a change of direction.
const MinRideS = 90

// SpaceBusLeftOnBus is the key space of BusLeftOnBus.
const SpaceBusLeftOnBus = 3

// BusLeftOnBus is the lock key of a bus's left_on_bus alerts (M8R.13a): ingest takes it before looking for the open
// alert, so two empty-bus scans of one bus can't both raise one (int4 space; a collision only serialises two buses).
func BusLeftOnBus(vehicleID int64) int32 { return int32(vehicleID % 2147483647) }

// SpaceTenantNotOnBus is the key space of TenantNotOnBus.
const SpaceTenantNotOnBus = 4

// TenantNotOnBus is the lock key of a school's not_on_bus judgment and clearance (M8R.14): ingest and driver/marks
// take it strictly after key spaces 1–3 (never before), so concurrent judgments and clearances serialise without
// deadlocks (int4 space; a collision only serialises two schools).
func TenantNotOnBus(tenantID int64) int32 { return int32(tenantID % 2147483647) }
