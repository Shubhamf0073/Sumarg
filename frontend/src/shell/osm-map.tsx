import { LocateFixed, Minus, Plus } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

export interface OsmLatLon {
  lat: number;
  lon: number;
}

export interface OsmMarker {
  id: string | number;
  lat: number;
  lon: number;
  label?: string;
  title?: string;
  tone?: "green" | "blue" | "amber" | "muted";
  heading?: number | null;
  kind?: "bus" | "stop" | "campus";
  selected?: boolean;
  draggable?: boolean;
}

const TILE_SIZE = 256;
const MIN_ZOOM = 5;
const MAX_ZOOM = 17;
const DEFAULT_CENTER: OsmLatLon = { lat: 23.0331, lon: 72.5256 }; // Ahmedabad / Gandhinagar

function clampLat(lat: number): number {
  return Math.max(-85.0511, Math.min(85.0511, lat));
}

function wrapLon(lon: number): number {
  return ((((lon + 180) % 360) + 360) % 360) - 180;
}

function latLonToWorld(lat: number, lon: number, zoom: number): { x: number; y: number } {
  const scale = TILE_SIZE * 2 ** zoom;
  const x = ((wrapLon(lon) + 180) / 360) * scale;
  const sinLat = Math.sin((clampLat(lat) * Math.PI) / 180);
  const y = (0.5 - Math.log((1 + sinLat) / (1 - sinLat)) / (4 * Math.PI)) * scale;
  return { x, y };
}

function worldToLatLon(wx: number, wy: number, zoom: number): OsmLatLon {
  const scale = TILE_SIZE * 2 ** zoom;
  const lon = wrapLon((wx / scale) * 360 - 180);
  const n = Math.PI - (2 * Math.PI * wy) / scale;
  const lat = clampLat((180 / Math.PI) * Math.atan(0.5 * (Math.exp(n) - Math.exp(-n))));
  return { lat, lon };
}

/** Standard Google precision-5 encoded polyline decoder (pure TypeScript, zero dependencies). */
export function decodeEncodedPolyline(encoded: string | null | undefined): OsmLatLon[] {
  if (!encoded) return [];
  const pts: OsmLatLon[] = [];
  let idx = 0;
  let lat = 0;
  let lon = 0;
  while (idx < encoded.length) {
    let b = 0;
    let shift = 0;
    let res = 0;
    do {
      b = encoded.charCodeAt(idx++) - 63;
      res |= (b & 0x1f) << shift;
      shift += 5;
    } while (b >= 0x20 && idx <= encoded.length);
    lat += res & 1 ? ~(res >> 1) : res >> 1;

    shift = 0;
    res = 0;
    do {
      b = encoded.charCodeAt(idx++) - 63;
      res |= (b & 0x1f) << shift;
      shift += 5;
    } while (b >= 0x20 && idx <= encoded.length);
    lon += res & 1 ? ~(res >> 1) : res >> 1;

    pts.push({ lat: lat / 1e5, lon: lon / 1e5 });
  }
  return pts;
}

function computeFit(
  points: readonly OsmLatLon[],
  width: number,
  height: number,
): { center: OsmLatLon; zoom: number } {
  if (points.length === 0) return { center: DEFAULT_CENTER, zoom: 12 };
  const first = points[0] ?? DEFAULT_CENTER;
  if (points.length === 1) return { center: first, zoom: 14 };

  let minLat = first.lat;
  let maxLat = first.lat;
  let minLon = first.lon;
  let maxLon = first.lon;
  for (const p of points) {
    if (p.lat < minLat) minLat = p.lat;
    if (p.lat > maxLat) maxLat = p.lat;
    if (p.lon < minLon) minLon = p.lon;
    if (p.lon > maxLon) maxLon = p.lon;
  }
  const center = { lat: (minLat + maxLat) / 2, lon: (minLon + maxLon) / 2 };
  const padW = Math.max(180, width - 88);
  const padH = Math.max(140, height - 88);

  for (let z = 15; z >= MIN_ZOOM; z--) {
    const a = latLonToWorld(maxLat, minLon, z);
    const b = latLonToWorld(minLat, maxLon, z);
    if (Math.abs(b.x - a.x) <= padW && Math.abs(b.y - a.y) <= padH) {
      return { center, zoom: z };
    }
  }
  return { center, zoom: MIN_ZOOM };
}

function markerFill(tone: OsmMarker["tone"]): string {
  switch (tone) {
    case "green":
      return "#15803d";
    case "amber":
      return "#b45309";
    case "muted":
      return "#64748b";
    default:
      return "#2446c8";
  }
}

/**
 * Zero-key interactive OpenStreetMap slippy canvas (Web Mercator EPSG:3857 raster tiles + SVG route/marker layer).
 * Supports pan, zoom, auto-fit, marker selection, draggable stop pins, and click-to-place coordinates.
 */
export function OsmSlippyMap(props: {
  markers: readonly OsmMarker[];
  polyline?: string | null;
  fitPoints?: readonly OsmLatLon[];
  focusPoint?: OsmLatLon | null;
  focusKey?: string | number | null;
  height?: string;
  className?: string;
  ariaLabel?: string;
  onSelectMarker?: (id: string | number) => void;
  onMapClick?: (pos: OsmLatLon) => void;
  onMarkerDragEnd?: (id: string | number, pos: OsmLatLon) => void;
}) {
  const boxRef = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState<{ w: number; h: number }>({ w: 720, h: 360 });
  const [center, setCenter] = useState<OsmLatLon>(DEFAULT_CENTER);
  const [zoom, setZoom] = useState<number>(12);
  const fittedRef = useRef(false);

  const dragRef = useRef<{
    mode: "pan" | "marker";
    markerId?: string | number;
    startX: number;
    startY: number;
    startWorldX: number;
    startWorldY: number;
    moved: boolean;
  } | null>(null);
  const [draggingMarker, setDraggingMarker] = useState<{
    id: string | number;
    lat: number;
    lon: number;
  } | null>(null);

  useEffect(() => {
    const el = boxRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const update = () => {
      const rect = el.getBoundingClientRect();
      if (rect.width > 0 && rect.height > 0) {
        setSize({ w: Math.round(rect.width), h: Math.round(rect.height) });
      }
    };
    update();
    const ro = new ResizeObserver(update);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const linePoints = useMemo(() => decodeEncodedPolyline(props.polyline), [props.polyline]);

  const allFitPoints = useMemo(() => {
    if (props.fitPoints && props.fitPoints.length > 0) return props.fitPoints;
    const pts: OsmLatLon[] = props.markers.map((m) => ({ lat: m.lat, lon: m.lon }));
    for (const p of linePoints) pts.push(p);
    return pts;
  }, [props.fitPoints, props.markers, linePoints]);

  const fitToBounds = useCallback(() => {
    if (allFitPoints.length === 0) return;
    const next = computeFit(allFitPoints, size.w, size.h);
    setCenter(next.center);
    setZoom(next.zoom);
    fittedRef.current = true;
  }, [allFitPoints, size.w, size.h]);

  useEffect(() => {
    if (!fittedRef.current && allFitPoints.length > 0 && size.w > 0) {
      fitToBounds();
    }
  }, [allFitPoints, size.w, fitToBounds]);

  useEffect(() => {
    if (props.focusKey == null || !props.focusPoint) return;
    setCenter({ lat: props.focusPoint.lat, lon: props.focusPoint.lon });
    setZoom((z) => Math.max(z, 14));
  }, [props.focusKey, props.focusPoint?.lat, props.focusPoint?.lon, props.focusPoint]);

  const centerWorld = latLonToWorld(center.lat, center.lon, zoom);
  const topLeftX = centerWorld.x - size.w / 2;
  const topLeftY = centerWorld.y - size.h / 2;

  const tiles = useMemo(() => {
    const maxTile = 2 ** zoom;
    const minTx = Math.floor(topLeftX / TILE_SIZE);
    const maxTx = Math.floor((topLeftX + size.w) / TILE_SIZE);
    const minTy = Math.max(0, Math.floor(topLeftY / TILE_SIZE));
    const maxTy = Math.min(maxTile - 1, Math.floor((topLeftY + size.h) / TILE_SIZE));
    const list: { key: string; url: string; left: number; top: number }[] = [];
    for (let tx = minTx; tx <= maxTx; tx++) {
      const wrappedX = ((tx % maxTile) + maxTile) % maxTile;
      for (let ty = minTy; ty <= maxTy; ty++) {
        list.push({
          key: `${zoom}:${tx}:${ty}`,
          url: `https://tile.openstreetmap.org/${zoom}/${wrappedX}/${ty}.png`,
          left: Math.round(tx * TILE_SIZE - topLeftX),
          top: Math.round(ty * TILE_SIZE - topLeftY),
        });
      }
    }
    return list;
  }, [zoom, topLeftX, topLeftY, size.w, size.h]);

  const svgPoints = useMemo(() => {
    if (linePoints.length < 2) return "";
    return linePoints
      .map((p) => {
        const w = latLonToWorld(p.lat, p.lon, zoom);
        return `${(w.x - topLeftX).toFixed(1)},${(w.y - topLeftY).toFixed(1)}`;
      })
      .join(" ");
  }, [linePoints, zoom, topLeftX, topLeftY]);

  const stepZoom = (delta: number) => {
    setZoom((z) => Math.max(MIN_ZOOM, Math.min(MAX_ZOOM, z + delta)));
  };

  return (
    <div
      ref={boxRef}
      className={props.className ?? "card"}
      role="application"
      aria-label={props.ariaLabel ?? "OpenStreetMap live map"}
      style={{
        position: "relative",
        height: props.height ?? "clamp(300px, 46vh, 440px)",
        overflow: "hidden",
        userSelect: "none",
        touchAction: "none",
        background: "var(--surface-2)",
        cursor: props.onMapClick ? "crosshair" : "grab",
      }}
      onWheel={(e) => {
        e.preventDefault();
        stepZoom(e.deltaY < 0 ? 1 : -1);
      }}
      onPointerDown={(e) => {
        if ((e.target as HTMLElement).closest("[data-map-ctrl]")) return;
        e.currentTarget.setPointerCapture(e.pointerId);
        dragRef.current = {
          mode: "pan",
          startX: e.clientX,
          startY: e.clientY,
          startWorldX: centerWorld.x,
          startWorldY: centerWorld.y,
          moved: false,
        };
      }}
      onPointerMove={(e) => {
        const d = dragRef.current;
        if (!d) return;
        const dx = e.clientX - d.startX;
        const dy = e.clientY - d.startY;
        if (Math.abs(dx) > 4 || Math.abs(dy) > 4) d.moved = true;
        if (d.mode === "pan") {
          setCenter(worldToLatLon(d.startWorldX - dx, d.startWorldY - dy, zoom));
        } else if (d.mode === "marker" && d.markerId != null) {
          const pos = worldToLatLon(d.startWorldX + dx, d.startWorldY + dy, zoom);
          setDraggingMarker({ id: d.markerId, lat: pos.lat, lon: pos.lon });
        }
      }}
      onPointerUp={(e) => {
        const d = dragRef.current;
        dragRef.current = null;
        if (!d) return;
        if (d.mode === "marker" && d.markerId != null) {
          if (draggingMarker && d.moved) {
            props.onMarkerDragEnd?.(d.markerId, {
              lat: draggingMarker.lat,
              lon: draggingMarker.lon,
            });
          } else if (!d.moved) {
            props.onSelectMarker?.(d.markerId);
          }
          setDraggingMarker(null);
          return;
        }
        if (!d.moved && props.onMapClick && boxRef.current) {
          const rect = boxRef.current.getBoundingClientRect();
          const px = e.clientX - rect.left;
          const py = e.clientY - rect.top;
          props.onMapClick(worldToLatLon(topLeftX + px, topLeftY + py, zoom));
        }
      }}
    >
      {/* OpenStreetMap raster tile layer */}
      <div style={{ position: "absolute", inset: 0, pointerEvents: "none" }}>
        {tiles.map((tile) => (
          <img
            key={tile.key}
            src={tile.url}
            alt=""
            width={TILE_SIZE}
            height={TILE_SIZE}
            referrerPolicy="origin"
            draggable={false}
            style={{
              position: "absolute",
              left: tile.left,
              top: tile.top,
              width: TILE_SIZE,
              height: TILE_SIZE,
              maxWidth: "none",
              display: "block",
            }}
          />
        ))}
      </div>

      {/* Route polyline vector overlay */}
      {svgPoints && (
        <svg
          width={size.w}
          height={size.h}
          viewBox={`0 0 ${size.w} ${size.h}`}
          style={{ position: "absolute", inset: 0, pointerEvents: "none" }}
          aria-hidden="true"
        >
          <polyline
            points={svgPoints}
            fill="none"
            stroke="#ffffff"
            strokeWidth={7}
            strokeLinecap="round"
            strokeLinejoin="round"
            opacity={0.9}
          />
          <polyline
            points={svgPoints}
            fill="none"
            stroke="#2446c8"
            strokeWidth={4}
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      )}

      {/* Interactive bus, stop & campus markers */}
      {props.markers.map((m) => {
        const lat = draggingMarker?.id === m.id ? draggingMarker.lat : m.lat;
        const lon = draggingMarker?.id === m.id ? draggingMarker.lon : m.lon;
        const w = latLonToWorld(lat, lon, zoom);
        const x = w.x - topLeftX;
        const y = w.y - topLeftY;
        if (x < -80 || y < -80 || x > size.w + 80 || y > size.h + 80) return null;
        const bg = markerFill(m.tone);
        const isBus = m.kind === "bus";
        return (
          <button
            key={m.id}
            type="button"
            data-map-ctrl="marker"
            title={m.title ?? m.label}
            onClick={(ev) => {
              ev.stopPropagation();
              if (!m.draggable) props.onSelectMarker?.(m.id);
            }}
            onPointerDown={(ev) => {
              if (!m.draggable) return;
              ev.stopPropagation();
              boxRef.current?.setPointerCapture(ev.pointerId);
              dragRef.current = {
                mode: "marker",
                markerId: m.id,
                startX: ev.clientX,
                startY: ev.clientY,
                startWorldX: w.x,
                startWorldY: w.y,
                moved: false,
              };
            }}
            style={{
              position: "absolute",
              left: Math.round(x),
              top: Math.round(y),
              transform: "translate(-50%, -50%)",
              display: "inline-flex",
              alignItems: "center",
              justifyContent: "center",
              gap: 5,
              minWidth: isBus ? undefined : 26,
              height: isBus ? 28 : 26,
              padding: isBus ? "0 9px" : "0 6px",
              borderRadius: 999,
              border: m.selected ? "2.5px solid #c62828" : "2px solid #ffffff",
              background: bg,
              color: "#ffffff",
              fontSize: 11.5,
              fontWeight: 700,
              fontVariantNumeric: "tabular-nums",
              boxShadow: "0 2px 8px rgb(15 15 15 / 28%)",
              cursor: m.draggable ? "grab" : "pointer",
              whiteSpace: "nowrap",
              zIndex: m.selected ? 4 : isBus ? 3 : 2,
            }}
          >
            {isBus && m.heading != null && (
              <span
                aria-hidden="true"
                style={{
                  display: "inline-block",
                  transform: `rotate(${Math.round(m.heading)}deg)`,
                  lineHeight: 1,
                  fontSize: 10,
                }}
              >
                ▲
              </span>
            )}
            <span>{m.label ?? "•"}</span>
          </button>
        );
      })}

      {/* Zoom & Fit controls */}
      <div
        data-map-ctrl="toolbar"
        style={{
          position: "absolute",
          top: 10,
          right: 10,
          display: "flex",
          flexDirection: "column",
          gap: 4,
          zIndex: 5,
        }}
      >
        <button
          type="button"
          className="btn btn-outline btn-sm"
          aria-label="Zoom in"
          title="Zoom in"
          onClick={() => stepZoom(1)}
          style={{ width: 32, height: 32, padding: 0, background: "var(--surface)" }}
        >
          <Plus size={15} aria-hidden="true" />
        </button>
        <button
          type="button"
          className="btn btn-outline btn-sm"
          aria-label="Zoom out"
          title="Zoom out"
          onClick={() => stepZoom(-1)}
          style={{ width: 32, height: 32, padding: 0, background: "var(--surface)" }}
        >
          <Minus size={15} aria-hidden="true" />
        </button>
        {allFitPoints.length > 0 && (
          <button
            type="button"
            className="btn btn-outline btn-sm"
            aria-label="Fit all markers"
            title="Fit route / fleet"
            onClick={fitToBounds}
            style={{ width: 32, height: 32, padding: 0, background: "var(--surface)" }}
          >
            <LocateFixed size={14} aria-hidden="true" />
          </button>
        )}
      </div>

      {/* Required OpenStreetMap attribution */}
      <div
        data-map-ctrl="attribution"
        style={{
          position: "absolute",
          right: 6,
          bottom: 4,
          padding: "2px 7px",
          borderRadius: 4,
          background: "rgb(255 255 255 / 86%)",
          color: "#1f2937",
          fontSize: 10.5,
          lineHeight: 1.35,
          zIndex: 5,
        }}
      >
        ©{" "}
        <a
          href="https://www.openstreetmap.org/copyright"
          target="_blank"
          rel="noreferrer"
          style={{ color: "#2446c8", textDecoration: "none", fontWeight: 600 }}
        >
          OpenStreetMap
        </a>{" "}
        contributors
      </div>
    </div>
  );
}
