// Package protocol is the Go side of the unit ↔ cloud contract (docs/13).
//
// The JSON Schemas in ./schemas (copied from Previa Fleet, edited here with /device-protocol) are the source of
// truth; they are embedded and used by Validate. The message types
// are hand-written with the protocol's short JSON keys; TestTypes_CoverSchemaProperties fails
// if a schema property has no Go field.
package protocol
