import { ArrowDown, ArrowLeft, ArrowUp } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Link, useParams } from "react-router";
import { useMe } from "../api/auth";
import { type StopIn, type StopsBody, useRouteStops, useSaveStops } from "../api/routes";
import { loadMaps } from "../lib/maps";
import { can } from "../lib/perms";
import { useVocab } from "../lib/vocab";
import { type OsmMarker, OsmSlippyMap } from "../shell/osm-map";
import { ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";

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
  const v = useVocab();
  const stops = useRouteStops(id);
  const save = useSaveStops(id);
  const [draft, setDraft] = useState<Draft[] | null>(null);
  const canEdit = can(new Set(me.data?.permissions ?? []), "transport") && !me.data?.read_only;

  // Start (and restart after each save) from the server's copy.
  useEffect(() => {
    if (stops.data) setDraft(draftsOf(stops.data));
  }, [stops.data]);

  if (stops.error) return <ErrorBanner message={stops.error.message} />;
  if (!stops.data || !draft) {
    return (
      <section className="card">
        <LoadingTable rows={5} cols={6} />
      </section>
    );
  }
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
      <PageHeader
        title={`Stops · ${b.direction === "to_school" ? v.toDest : v.fromDest}`}
        subtitle={
          b.distance_m != null
            ? `${(b.distance_m / 1000).toFixed(1)} km by road · ${draft.length}/${MAX_STOPS} stops`
            : `${draft.length}/${MAX_STOPS} stops`
        }
        back={
          <Link to="/routes" className="page-back">
            <ArrowLeft size={14} aria-hidden="true" />
            Routes
          </Link>
        }
      />
      {b.polyline == null && (b.stops?.length ?? 0) > 0 && !dirty && (
        <ErrorBanner
          tone="warn"
          message={
            <div className="row" style={{ gap: 10, flexWrap: "wrap", alignItems: "center" }}>
              <span>
                <span className="bd bd-yellow" style={{ marginRight: 6 }}>
                  no path
                </span>
                The road path couldn't be computed when the stops were saved, so route-deviation
                alerts are off for this route.
              </span>
              {canEdit && (
                <button
                  className="btn btn-sm btn-outline"
                  type="button"
                  onClick={submit}
                  disabled={save.isPending}
                >
                  Try again
                </button>
              )}
            </div>
          }
        />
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
        <OsmStopsEditorMap
          campus={b.campus}
          campusCode={v.dest.slice(0, 1).toUpperCase()}
          stops={draft}
          polyline={positionsSame ? b.polyline : null}
          editable={canEdit}
          onAdd={add}
          onMove={(key, p) => edit(key, { lat: round6(p.lat), lon: round6(p.lon) })}
        />
      )}
      <section className="card mt12">
        <TableWrap>
          <table className="tbl">
            <thead>
              <tr>
                <th>#</th>
                <th>Name</th>
                <th>Lat</th>
                <th>Lon</th>
                <th>Radius (m)</th>
                <th>Planned (min:s)</th>
                {canEdit && <th />}
              </tr>
            </thead>
            <tbody>
              {draft.length === 0 && (
                <tr>
                  <td colSpan={canEdit ? 7 : 6} className="mut">
                    No stops yet. {canEdit && "Click the map to add one, or use Add stop below."}
                  </td>
                </tr>
              )}
              {draft.map((d, i) => (
                <tr key={d.key}>
                  <td className="b num">{i + 1}</td>
                  <td>
                    <input
                      className="inp"
                      maxLength={80}
                      style={{ minWidth: 160 }}
                      required
                      disabled={!canEdit}
                      value={d.name}
                      onChange={(e) => edit(d.key, { name: e.target.value })}
                    />
                  </td>
                  {(["lat", "lon"] as const).map((k) => (
                    <td key={k}>
                      <input
                        className="inp num"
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
                      className="inp num"
                      type="number"
                      min={20}
                      max={300}
                      style={{ width: 84 }}
                      disabled={!canEdit}
                      value={d.radius_m}
                      onChange={(e) => edit(d.key, { radius_m: Number(e.target.value) })}
                    />
                  </td>
                  <td className="num">
                    {positionsSame && canEdit ? (
                      <input
                        className="inp num"
                        type="number"
                        min={0}
                        max={1440}
                        style={{ width: 84 }}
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
                      <div className="row nowrap" style={{ gap: 4, justifyContent: "flex-end" }}>
                        <button
                          className="btn btn-sm btn-outline"
                          type="button"
                          aria-label="Move up"
                          disabled={i === 0}
                          onClick={() => move(i, -1)}
                        >
                          <ArrowUp size={14} aria-hidden="true" />
                        </button>
                        <button
                          className="btn btn-sm btn-outline"
                          type="button"
                          aria-label="Move down"
                          disabled={i === draft.length - 1}
                          onClick={() => move(i, 1)}
                        >
                          <ArrowDown size={14} aria-hidden="true" />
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
        </TableWrap>
      </section>
      {canEdit && (
        <div className="mt12" style={{ display: "grid", gap: 8 }}>
          {!positionsSame && (
            <ErrorBanner
              tone="info"
              message="Positions changed: saving asks Google once for the road path and every stop's planned time."
            />
          )}
          {save.data?.routing_failed && (
            <ErrorBanner
              tone="warn"
              message="Saved, but the road path couldn't be computed. Try again from the banner above."
            />
          )}
          {save.error && <ErrorBanner message={save.error.message} />}
          <div className="row" style={{ gap: 8, flexWrap: "wrap" }}>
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
            <span className="mut fs12 num">
              {draft.length}/{MAX_STOPS} stops
            </span>
          </div>
        </div>
      )}
    </>
  );
}

function OsmStopsEditorMap(props: {
  campus: LatLon;
  campusCode: string;
  stops: Draft[];
  polyline: string | null | undefined;
  editable: boolean;
  onAdd: (p: LatLon) => void;
  onMove: (key: string, p: LatLon) => void;
}) {
  const markers: OsmMarker[] = [
    {
      id: "campus",
      lat: props.campus.lat,
      lon: props.campus.lon,
      label: props.campusCode,
      title: "Campus",
      tone: "green",
      kind: "campus",
    },
    ...props.stops.map((s, i) => ({
      id: s.key,
      lat: s.lat,
      lon: s.lon,
      label: String(i + 1),
      title: `${i + 1}. ${s.name}`,
      tone: "blue" as const,
      kind: "stop" as const,
      draggable: props.editable,
    })),
  ];
  const fallbackLine =
    !props.polyline && props.stops.length > 0
      ? [...props.stops.map((s) => ({ lat: s.lat, lon: s.lon })), props.campus]
      : null;
  return (
    <OsmSlippyMap
      height="clamp(300px, 45vh, 420px)"
      ariaLabel={
        props.editable ? "Route map: click to add a stop, drag a stop to move it" : "Route map"
      }
      markers={markers}
      polyline={props.polyline}
      fitPoints={
        fallbackLine ?? [
          props.campus,
          ...props.stops.map((s) => ({ lat: s.lat, lon: s.lon })),
        ]
      }
      onMapClick={props.editable ? props.onAdd : undefined}
      onMarkerDragEnd={
        props.editable ? (id, p) => props.onMove(String(id), p) : undefined
      }
    />
  );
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

  if (loadError) return <ErrorBanner tone="warn" message={loadError} />;
  return (
    <div
      ref={el}
      className="card"
      style={{ height: "clamp(300px, 45vh, 420px)", overflow: "hidden" }}
      role="application"
      aria-label={
        props.editable ? "Route map: click to add a stop, drag a stop to move it" : "Route map"
      }
    />
  );
}
