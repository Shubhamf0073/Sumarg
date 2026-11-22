import { importLibrary, setOptions } from "@googlemaps/js-api-loader";
import { useEffect, useRef, useState } from "react";
import { Link, useParams } from "react-router";
import { useMe } from "../api/auth";
import { type StopIn, type StopsBody, useRouteStops, useSaveStops } from "../api/routes";
import { can } from "../lib/perms";
import { DIRECTION } from "./routes";

/** Phase 1 limit (docs/05 §14); the API refuses more. */
const MAX_STOPS = 25;

/** A stop being edited. `key` keeps React rows stable while ids are still unknown for new stops. */
type Draft = {
  key: string;
  id?: number;
  name: string;
  lat: number;
  lon: number;
  radius_m: number;
  planned_offset_s: number;
};

type LatLon = { lat: number; lon: number };

let nextKey = 0;
const newKey = () => `n${nextKey++}`;

/** 6 decimals ≈ 0.1 m: plenty, and keeps "same position" comparisons stable after a drag. */
const round6 = (n: number) => Math.round(n * 1e6) / 1e6;

function draftsOf(b: StopsBody): Draft[] {
  return (b.stops ?? []).map((s) => ({
    key: `s${s.id}`,
    id: s.id,
    name: s.name,
    lat: s.lat,
    lon: s.lon,
    radius_m: s.radius_m,
    planned_offset_s: s.planned_offset_s,
  }));
}

/** Same ordered positions as stored: saving won't call Google, and typed offsets are kept. */
function samePositions(a: Draft[], stored: StopsBody): boolean {
  const s = stored.stops ?? [];
  return a.length === s.length && a.every((d, i) => d.lat === s[i]?.lat && d.lon === s[i]?.lon);
}

function mmss(sec: number): string {
  return `${Math.floor(sec / 60)}:${String(sec % 60).padStart(2, "0")}`;
}

/** `/routes/:id`: place, drag, reorder and rename the route's stops; saving computes the path once (docs/05 §14). */
export function RouteEditorPage() {
  const id = Number(useParams().id);
  const me = useMe();
  const stops = useRouteStops(id);
  const save = useSaveStops(id);
  const [draft, setDraft] = useState<Draft[] | null>(null);
  const canEdit = can(new Set(me.data?.permissions ?? []), "transport") && !me.data?.read_only;

  // Start (and restart after each save) from the server's copy.
  useEffect(() => {
    if (stops.data) setDraft(draftsOf(stops.data));
  }, [stops.data]);

  if (stops.error) return <p role="alert">{stops.error.message}</p>;
  if (!stops.data || !draft) return <p className="mut">Loading…</p>;
  const b = stops.data;
  const positionsSame = samePositions(draft, b);
  const dirty =
    !positionsSame ||
    draft.some((d, i) => {
      const s = b.stops?.[i];
      return (
        !s ||
        d.id !== s.id ||
        d.name !== s.name ||
        d.radius_m !== s.radius_m ||
        d.planned_offset_s !== s.planned_offset_s
      );
    });
  const edit = (key: string, patch: Partial<Draft>) =>
    setDraft(draft.map((d) => (d.key === key ? { ...d, ...patch } : d)));
  const move = (i: number, by: number) => {
    const j = i + by;
    if (j < 0 || j >= draft.length) return;
    const out = [...draft];
    [out[i], out[j]] = [out[j] as Draft, out[i] as Draft];
    setDraft(out);
  };
  const add = (p: LatLon) => {
    if (!canEdit || draft.length >= MAX_STOPS) return;
    setDraft([
      ...draft,
      {
        key: newKey(),
        name: `Stop ${draft.length + 1}`,
        lat: round6(p.lat),
        lon: round6(p.lon),
        radius_m: 60,
        planned_offset_s: 0,
      },
    ]);
  };
  const submit = () => {
    const body: StopIn[] = draft.map((d) => ({
      ...(d.id ? { id: d.id } : {}),
      name: d.name.trim(),
      lat: d.lat,
      lon: d.lon,
      radius_m: d.radius_m,
      // Typed offsets count only when the positions didn't change (else the server computes them all).
      ...(positionsSame ? { planned_offset_s: d.planned_offset_s } : {}),
    }));
    save.mutate({ version: b.version, stops: body });
  };

  return (
    <>
      <div className="row" style={{ alignItems: "center", marginBottom: 16, gap: 12 }}>
        <Link to="/routes" className="btn btn-sm btn-outline">
          ← Routes
        </Link>
        <h1 className="fs20 b">Stops · {DIRECTION[b.direction]}</h1>
        <span className="sp" style={{ flex: 1 }} />
        {b.distance_m != null && (
          <span className="mut">{(b.distance_m / 1000).toFixed(1)} km by road</span>
        )}
      </div>
      {b.polyline == null && (b.stops?.length ?? 0) > 0 && !dirty && (
        <p role="status" className="card mb12" style={{ padding: 12 }}>
          <span className="bd bd-yellow">no path</span> The road path couldn't be computed when the
          stops were saved, so route-deviation alerts are off for this route.
          {canEdit && (
            <button
              className="btn btn-sm btn-outline"
              type="button"
              style={{ marginLeft: 8 }}
              onClick={submit}
              disabled={save.isPending}
            >
              Try again
            </button>
          )}
        </p>
      )}
      {b.maps_key ? (
        <StopsMap
          mapsKey={b.maps_key}
          campus={b.campus}
          stops={draft}
          // A path for other positions would mislead; show it only while it matches.
          polyline={positionsSame ? b.polyline : null}
          editable={canEdit}
          onAdd={add}
          onMove={(key, p) => edit(key, { lat: round6(p.lat), lon: round6(p.lon) })}
        />
      ) : (
        <p className="mut mb12">
          The map isn't configured here (no Maps key); enter each stop's coordinates below.
        </p>
      )}
      <section className="card mt12">
        <table className="tbl">
          <thead>
            <tr>
              <th>#</th>
              <th>Name</th>
              <th>Lat</th>
              <th>Lon</th>
              <th>Radius (m)</th>
              <th>Planned (min:s from start)</th>
              {canEdit && <th />}
            </tr>
          </thead>
          <tbody>
            {draft.length === 0 && (
              <tr>
                <td colSpan={7} className="mut">
                  No stops yet.{" "}
                  {canEdit && (b.maps_key ? "Click the map to add one." : "Add one below.")}
                </td>
              </tr>
            )}
            {draft.map((d, i) => (
              <tr key={d.key}>
                <td className="b">{i + 1}</td>
                <td>
                  <input
                    className="inp"
                    maxLength={80}
                    required
                    disabled={!canEdit}
                    value={d.name}
                    onChange={(e) => edit(d.key, { name: e.target.value })}
                  />
                </td>
                {(["lat", "lon"] as const).map((k) => (
                  <td key={k}>
                    <input
                      className="inp"
                      type="number"
                      step="0.000001"
                      min={k === "lat" ? -90 : -180}
                      max={k === "lat" ? 90 : 180}
                      style={{ width: 120 }}
                      disabled={!canEdit}
                      value={d[k]}
                      onChange={(e) => edit(d.key, { [k]: round6(Number(e.target.value)) })}
                    />
                  </td>
                ))}
                <td>
                  <input
                    className="inp"
                    type="number"
                    min={20}
                    max={300}
                    style={{ width: 80 }}
                    disabled={!canEdit}
                    value={d.radius_m}
                    onChange={(e) => edit(d.key, { radius_m: Number(e.target.value) })}
                  />
                </td>
                <td>
                  {positionsSame && canEdit ? (
                    <input
                      className="inp"
                      type="number"
                      min={0}
                      max={1440}
                      style={{ width: 80 }}
                      title="minutes from the route start"
                      value={Math.round(d.planned_offset_s / 60)}
                      onChange={(e) =>
                        edit(d.key, {
                          planned_offset_s: Math.max(0, Math.round(Number(e.target.value) * 60)),
                        })
                      }
                    />
                  ) : (
                    <span className="mut">
                      {positionsSame ? mmss(d.planned_offset_s) : "computed on save"}
                    </span>
                  )}
                </td>
                {canEdit && (
                  <td>
                    <div className="row" style={{ gap: 4 }}>
                      <button
                        className="btn btn-sm btn-outline"
                        type="button"
                        aria-label="Move up"
                        disabled={i === 0}
                        onClick={() => move(i, -1)}
                      >
                        ↑
                      </button>
                      <button
                        className="btn btn-sm btn-outline"
                        type="button"
                        aria-label="Move down"
                        disabled={i === draft.length - 1}
                        onClick={() => move(i, 1)}
                      >
                        ↓
                      </button>
                      <button
                        className="btn btn-sm btn-outline"
                        type="button"
                        onClick={() => setDraft(draft.filter((x) => x.key !== d.key))}
                      >
                        Remove
                      </button>
                    </div>
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </section>
      {canEdit && (
        <>
          {!positionsSame && (
            <p className="mut mt8">
              Positions changed: saving asks Google once for the road path and every stop's planned
              time.
            </p>
          )}
          {save.data?.routing_failed && (
            <p role="alert" className="mt8">
              Saved, but the road path couldn't be computed. Try again from the banner above.
            </p>
          )}
          {save.error && (
            <p role="alert" className="mt8">
              {save.error.message}
            </p>
          )}
          <div className="row mt12" style={{ gap: 8 }}>
            {!b.maps_key && (
              <button
                className="btn btn-outline"
                type="button"
                disabled={draft.length >= MAX_STOPS}
                onClick={() => add(draft.at(-1) ?? b.campus)}
              >
                Add stop
              </button>
            )}
            <button
              className="btn btn-primary"
              type="button"
              disabled={!dirty || save.isPending || draft.some((d) => !d.name.trim())}
              onClick={submit}
            >
              {save.isPending ? "Saving…" : "Save stops"}
            </button>
            {dirty && (
              <button
                className="btn btn-outline"
                type="button"
                onClick={() => setDraft(draftsOf(b))}
              >
                Discard changes
              </button>
            )}
            <span className="mut" style={{ alignSelf: "center" }}>
              {draft.length}/{MAX_STOPS} stops
            </span>
          </div>
        </>
      )}
    </>
  );
}

let mapsKeySet = false;

/** Loads Maps JavaScript once per page with the server-provided browser key (setOptions may only run once). */
function loadMaps(key: string) {
  if (!mapsKeySet) {
    setOptions({ key, v: "weekly" });
    mapsKeySet = true;
  }
  return Promise.all([importLibrary("maps"), importLibrary("marker"), importLibrary("geometry")]);
}

function StopsMap(props: {
  mapsKey: string;
  campus: LatLon;
  stops: Draft[];
  polyline: string | null | undefined;
  editable: boolean;
  onAdd: (p: LatLon) => void;
  onMove: (key: string, p: LatLon) => void;
}) {
  const el = useRef<HTMLDivElement>(null);
  const map = useRef<google.maps.Map | null>(null);
  const markers = useRef<google.maps.Marker[]>([]);
  const line = useRef<google.maps.Polyline | null>(null);
  const [ready, setReady] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  // Map listeners are attached once; they call the latest handlers through this ref.
  const handlers = useRef(props);
  handlers.current = props;

  // Once per mount (through the ref: the key and campus don't change while the editor is open).
  useEffect(() => {
    let cancelled = false;
    const { mapsKey, campus, stops } = handlers.current;
    loadMaps(mapsKey)
      .then(([{ Map: GoogleMap }]) => {
        if (cancelled || !el.current) return;
        const first = stops[0];
        map.current = new GoogleMap(el.current, {
          center: first ? { lat: first.lat, lng: first.lon } : { lat: campus.lat, lng: campus.lon },
          zoom: 13,
          clickableIcons: false,
          streetViewControl: false,
        });
        map.current.addListener("click", (e: google.maps.MapMouseEvent) => {
          if (e.latLng && handlers.current.editable) {
            handlers.current.onAdd({ lat: e.latLng.lat(), lon: e.latLng.lng() });
          }
        });
        new google.maps.Marker({
          map: map.current,
          position: { lat: campus.lat, lng: campus.lon },
          label: { text: "S", color: "#fff", fontWeight: "700" },
          title: "School",
          icon: {
            path: google.maps.SymbolPath.CIRCLE,
            scale: 12,
            fillColor: "#16a34a",
            fillOpacity: 1,
            strokeColor: "#fff",
            strokeWeight: 2,
          },
        });
        setReady(true);
      })
      .catch(
        () => !cancelled && setLoadError("The map couldn't load. Edit the stops in the table."),
      );
    return () => {
      cancelled = true;
    };
  }, []);

  // Stop markers follow the draft (numbered in route order; draggable when editable).
  useEffect(() => {
    if (!ready || !map.current) return;
    for (const m of markers.current) m.setMap(null);
    markers.current = props.stops.map((s, i) => {
      const m = new google.maps.Marker({
        map: map.current,
        position: { lat: s.lat, lng: s.lon },
        label: { text: String(i + 1), color: "#fff", fontWeight: "700" },
        title: s.name,
        draggable: props.editable,
      });
      m.addListener("dragend", (e: google.maps.MapMouseEvent) => {
        if (e.latLng) handlers.current.onMove(s.key, { lat: e.latLng.lat(), lon: e.latLng.lng() });
      });
      return m;
    });
  }, [ready, props.stops, props.editable]);

  // The stored road path, while it matches the positions on the map.
  useEffect(() => {
    if (!ready || !map.current) return;
    line.current?.setMap(null);
    line.current = props.polyline
      ? new google.maps.Polyline({
          map: map.current,
          path: google.maps.geometry.encoding.decodePath(props.polyline),
          strokeColor: "#2563eb",
          strokeWeight: 4,
          strokeOpacity: 0.8,
        })
      : null;
  }, [ready, props.polyline]);

  if (loadError) return <p role="alert">{loadError}</p>;
  return (
    <div
      ref={el}
      className="card"
      style={{ height: 420 }}
      role="application"
      aria-label={
        props.editable ? "Route map: click to add a stop, drag a stop to move it" : "Route map"
      }
    />
  );
}
