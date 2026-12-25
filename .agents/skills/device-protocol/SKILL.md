---
name: device-protocol
description: "Update the unit-to-cloud MQTT v1 contract across JSON schemas, test examples, docs/13, Go types, firmware C++ codec, ingest parser, and simulator in one atomic change."
---
# Additive MQTT Device Protocol Change (`/device-protocol`)

Source of truth: `backend/platform/protocol/schemas/*.v1.json`. Rules: `bash .agents/scripts/docsec.sh docs/13-device-protocol.md "7. Versioning"`.

1. **Additive-Only Gate**: Within v1, only optional fields, new event kinds, or new commands are permitted. Any removal, rename, retype, or tightened constraint requires `/org-decision` (`exec-cto` on **Carbon**) for v2 dual-topic support. Keep JSON keys 2–4 chars (`docs/13 §8` Rev R data budget).
2. Update `backend/platform/protocol/schemas/*.v1.json`, add/update examples in `backend/platform/protocol/testdata/examples/`, extend `platform/protocol/types.go`, and verify `go test ./platform/protocol/...`.
3. Update `docs/13-device-protocol.md` tables, examples, and byte-budget notes.
4. Update `firmware/src/logic/codec*` with native host tests (`make fw-test`) validating serialization/parsing against the example payloads.
5. Update `backend/internal/ingest/` (never trusting topic `{tk}`, preserving `(unit_id, seq)` idempotency) and `tools/simulator` (`rev-r-*` scenario exercising the change).
6. Run `sec-auditor` (`Carbon`) on the protocol diff before closeout. End with `### Next Step`.
