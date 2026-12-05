module github.com/Shubhamf0073/previa-school-fleet/tools/simulator

go 1.27

toolchain go1.27.4

require (
	github.com/Shubhamf0073/previa-school-fleet/backend v0.0.0
	github.com/jackc/pgx/v5 v5.13.0
	github.com/mochi-mqtt/server/v2 v2.7.9
)

require (
	github.com/caarlos0/env/v11 v11.4.1 // indirect
	github.com/danielgtaylor/huma/v2 v2.40.0 // indirect
	github.com/go-chi/chi/v5 v5.5.0 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.3 // indirect
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3 // indirect
	golang.org/x/crypto v0.59.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
)

replace github.com/Shubhamf0073/previa-school-fleet/backend => ../../backend
