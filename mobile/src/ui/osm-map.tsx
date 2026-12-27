import Ionicons from "@expo/vector-icons/Ionicons";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Image,
  type LayoutChangeEvent,
  PanResponder,
  Pressable,
  StyleSheet,
  View,
} from "react-native";
import { bold } from "./font";
import { Text } from "./text";
import { useTheme } from "./theme";

export type OsmCoord = { latitude: number; longitude: number };

export type OsmMobilePin = {
  id: string | number;
  latitude: number;
  longitude: number;
  label?: string;
  tone?: "bus" | "stop" | "campus";
  heading?: number | null;
};

const TILE_SIZE = 256;
const MIN_ZOOM = 5;
const MAX_ZOOM = 17;
const TILE_HEADERS = {
  "User-Agent": "SumargCampusBusSafety/1.0 (+https://sumarg.previasoftwares.com)",
};

function clampLat(lat: number): number {
  return Math.max(-85.0511, Math.min(85.0511, lat));
}

function wrapLon(lon: number): number {
  return ((((lon + 180) % 360) + 360) % 360) - 180;
}

function project(lat: number, lon: number, zoom: number): { x: number; y: number } {
  const scale = TILE_SIZE * 2 ** zoom;
  const x = ((wrapLon(lon) + 180) / 360) * scale;
  const s = Math.sin((clampLat(lat) * Math.PI) / 180);
  const y = (0.5 - Math.log((1 + s) / (1 - s)) / (4 * Math.PI)) * scale;
  return { x, y };
}

function unproject(wx: number, wy: number, zoom: number): OsmCoord {
  const scale = TILE_SIZE * 2 ** zoom;
  const longitude = wrapLon((wx / scale) * 360 - 180);
  const n = Math.PI - (2 * Math.PI * wy) / scale;
  const latitude = clampLat((180 / Math.PI) * Math.atan(0.5 * (Math.exp(n) - Math.exp(-n))));
  return { latitude, longitude };
}

function fitBounds(
  coords: readonly OsmCoord[],
  width: number,
  height: number,
  fallback: OsmCoord,
): { center: OsmCoord; zoom: number } {
  if (coords.length === 0) return { center: fallback, zoom: 13 };
  const first = coords[0] ?? fallback;
  if (coords.length === 1) return { center: first, zoom: 14 };

  let minLat = first.latitude;
  let maxLat = first.latitude;
  let minLon = first.longitude;
  let maxLon = first.longitude;
  for (const c of coords) {
    if (c.latitude < minLat) minLat = c.latitude;
    if (c.latitude > maxLat) maxLat = c.latitude;
    if (c.longitude < minLon) minLon = c.longitude;
    if (c.longitude > maxLon) maxLon = c.longitude;
  }
  const center = {
    latitude: (minLat + maxLat) / 2,
    longitude: (minLon + maxLon) / 2,
  };
  const padW = Math.max(140, width - 72);
  const padH = Math.max(120, height - 72);
  for (let z = 15; z >= MIN_ZOOM; z--) {
    const a = project(maxLat, minLon, z);
    const b = project(minLat, maxLon, z);
    if (Math.abs(b.x - a.x) <= padW && Math.abs(b.y - a.y) <= padH) {
      return { center, zoom: z };
    }
  }
  return { center, zoom: 12 };
}

/**
 * Pure React Native OpenStreetMap slippy view (zero API key, zero Google Play Services key crash,
 * zero extra npm dependencies). Supports pan gesture, +/- zoom, recenter, route polyline segments,
 * and high-contrast stop & live bus pins.
 */
export function OsmMapView({
  center: initialCenter,
  polyline = [],
  pins = [],
}: {
  center: OsmCoord;
  polyline?: readonly OsmCoord[];
  pins?: readonly OsmMobilePin[];
}) {
  const theme = useTheme();
  const [size, setSize] = useState<{ w: number; h: number }>({ w: 360, h: 280 });
  const [center, setCenter] = useState<OsmCoord>(initialCenter);
  const [zoom, setZoom] = useState<number>(13);
  const fittedKey = useRef<string>("");

  const allPoints = useMemo(() => {
    const out: OsmCoord[] = [];
    for (const p of pins) out.push({ latitude: p.latitude, longitude: p.longitude });
    for (const c of polyline) out.push(c);
    if (out.length === 0) out.push(initialCenter);
    return out;
  }, [pins, polyline, initialCenter]);

  const recenter = useCallback(() => {
    const fit = fitBounds(allPoints, size.w, size.h, initialCenter);
    setCenter(fit.center);
    setZoom(fit.zoom);
  }, [allPoints, size.w, size.h, initialCenter]);

  const routeSignature = `${initialCenter.latitude.toFixed(3)},${initialCenter.longitude.toFixed(3)}:${polyline.length}`;
  useEffect(() => {
    if (fittedKey.current !== routeSignature && size.w > 0) {
      fittedKey.current = routeSignature;
      recenter();
    }
  }, [routeSignature, size.w, recenter]);

  const centerRef = useRef({ center, zoom });
  centerRef.current = { center, zoom };
  const dragStartWorld = useRef<{ x: number; y: number; z: number }>({ x: 0, y: 0, z: 13 });

  const panResponder = useMemo(
    () =>
      PanResponder.create({
        onStartShouldSetPanResponder: () => true,
        onMoveShouldSetPanResponder: (_, g) => Math.abs(g.dx) > 3 || Math.abs(g.dy) > 3,
        onPanResponderGrant: () => {
          const cur = centerRef.current;
          const w = project(cur.center.latitude, cur.center.longitude, cur.zoom);
          dragStartWorld.current = { x: w.x, y: w.y, z: cur.zoom };
        },
        onPanResponderMove: (_, g) => {
          const s = dragStartWorld.current;
          setCenter(unproject(s.x - g.dx, s.y - g.dy, s.z));
        },
      }),
    [],
  );

  const onLayout = (e: LayoutChangeEvent) => {
    const { width, height } = e.nativeEvent.layout;
    if (width > 0 && height > 0) {
      setSize({ w: Math.round(width), h: Math.round(height) });
    }
  };

  const centerWorld = project(center.latitude, center.longitude, zoom);
  const topLeftX = centerWorld.x - size.w / 2;
  const topLeftY = centerWorld.y - size.h / 2;

  const tiles = useMemo(() => {
    const maxTile = 2 ** zoom;
    const minTx = Math.floor(topLeftX / TILE_SIZE);
    const maxTx = Math.floor((topLeftX + size.w) / TILE_SIZE);
    const minTy = Math.max(0, Math.floor(topLeftY / TILE_SIZE));
    const maxTy = Math.min(maxTile - 1, Math.floor((topLeftY + size.h) / TILE_SIZE));
    const out: { key: string; uri: string; left: number; top: number }[] = [];
    for (let tx = minTx; tx <= maxTx; tx++) {
      const wrappedX = ((tx % maxTile) + maxTile) % maxTile;
      for (let ty = minTy; ty <= maxTy; ty++) {
        out.push({
          key: `${zoom}:${tx}:${ty}`,
          uri: `https://tile.openstreetmap.org/${zoom}/${wrappedX}/${ty}.png`,
          left: Math.round(tx * TILE_SIZE - topLeftX),
          top: Math.round(ty * TILE_SIZE - topLeftY),
        });
      }
    }
    return out;
  }, [zoom, topLeftX, topLeftY, size.w, size.h]);

  const segments = useMemo(() => {
    if (polyline.length < 2) return [];
    const stride = polyline.length > 80 ? Math.ceil(polyline.length / 80) : 1;
    const sampled: OsmCoord[] = [];
    for (let i = 0; i < polyline.length; i += stride) {
      const pt = polyline[i];
      if (pt) sampled.push(pt);
    }
    const lastPt = polyline[polyline.length - 1];
    if (lastPt && sampled[sampled.length - 1] !== lastPt) sampled.push(lastPt);

    const out: { key: string; cx: number; cy: number; len: number; deg: number }[] = [];
    for (let i = 1; i < sampled.length; i++) {
      const prev = sampled[i - 1];
      const curr = sampled[i];
      if (!prev || !curr) continue;
      const a = project(prev.latitude, prev.longitude, zoom);
      const b = project(curr.latitude, curr.longitude, zoom);
      const x1 = a.x - topLeftX;
      const y1 = a.y - topLeftY;
      const x2 = b.x - topLeftX;
      const y2 = b.y - topLeftY;
      const dx = x2 - x1;
      const dy = y2 - y1;
      const len = Math.hypot(dx, dy);
      if (len < 1.5) continue;
      out.push({
        key: `seg-${i}`,
        cx: (x1 + x2) / 2,
        cy: (y1 + y2) / 2,
        len,
        deg: (Math.atan2(dy, dx) * 180) / Math.PI,
      });
    }
    return out;
  }, [polyline, zoom, topLeftX, topLeftY]);

  return (
    <View
      testID="osm-map-view"
      onLayout={onLayout}
      style={[st.container, { backgroundColor: theme.surfaceSubtle }]}
    >
      <View style={StyleSheet.absoluteFill} {...panResponder.panHandlers}>
        {tiles.map((tile) => (
          <Image
            key={tile.key}
            source={{ uri: tile.uri, headers: TILE_HEADERS }}
            style={[st.tile, { left: tile.left, top: tile.top }]}
          />
        ))}

        {/* Route polyline segments */}
        {segments.map((seg) => (
          <View
            key={seg.key}
            pointerEvents="none"
            style={[
              st.segment,
              {
                width: seg.len + 2,
                left: seg.cx - (seg.len + 2) / 2,
                top: seg.cy - 2.5,
                backgroundColor: theme.primary,
                transform: [{ rotate: `${seg.deg.toFixed(1)}deg` }],
              },
            ]}
          />
        ))}

        {/* Stop & live bus pins */}
        {pins.map((pin) => {
          const p = project(pin.latitude, pin.longitude, zoom);
          const x = p.x - topLeftX;
          const y = p.y - topLeftY;
          if (x < -60 || y < -60 || x > size.w + 60 || y > size.h + 60) return null;
          const isBus = pin.tone === "bus";
          const bg = isBus ? theme.primary : theme.green;
          return (
            <View
              key={pin.id}
              pointerEvents="none"
              style={[
                st.pin,
                {
                  left: Math.round(x),
                  top: Math.round(y),
                  backgroundColor: bg,
                  borderColor: isBus && theme.dark ? theme.lime : "#ffffff",
                  zIndex: isBus ? 4 : 3,
                },
              ]}
            >
              <Ionicons
                name={isBus ? "bus" : "location"}
                size={13}
                color="#ffffff"
              />
              {pin.label ? (
                <Text numberOfLines={1} style={st.pinText}>
                  {pin.label}
                </Text>
              ) : null}
            </View>
          );
        })}
      </View>

      {/* Tactile zoom & recenter toolbar */}
      <View style={st.toolbar}>
        <Pressable
          accessibilityRole="button"
          accessibilityLabel="Zoom in"
          onPress={() => setZoom((z) => Math.min(MAX_ZOOM, z + 1))}
          style={[st.toolBtn, { backgroundColor: theme.surface, borderColor: theme.border }]}
        >
          <Ionicons name="add" size={18} color={theme.ink} />
        </Pressable>
        <Pressable
          accessibilityRole="button"
          accessibilityLabel="Zoom out"
          onPress={() => setZoom((z) => Math.max(MIN_ZOOM, z - 1))}
          style={[st.toolBtn, { backgroundColor: theme.surface, borderColor: theme.border }]}
        >
          <Ionicons name="remove" size={18} color={theme.ink} />
        </Pressable>
        <Pressable
          accessibilityRole="button"
          accessibilityLabel="Recenter map"
          onPress={recenter}
          style={[st.toolBtn, { backgroundColor: theme.surface, borderColor: theme.border }]}
        >
          <Ionicons name="locate-outline" size={17} color={theme.primaryInk} />
        </Pressable>
      </View>

      {/* Required OpenStreetMap attribution */}
      <View style={st.attribution} pointerEvents="none">
        <Text style={st.attributionText}>© OpenStreetMap contributors</Text>
      </View>
    </View>
  );
}

const st = StyleSheet.create({
  container: { flex: 1, overflow: "hidden", position: "relative" },
  tile: { position: "absolute", width: TILE_SIZE, height: TILE_SIZE },
  segment: {
    position: "absolute",
    height: 5,
    borderRadius: 3,
    borderWidth: 1,
    borderColor: "#ffffff",
  },
  pin: {
    position: "absolute",
    flexDirection: "row",
    alignItems: "center",
    gap: 4,
    paddingHorizontal: 8,
    paddingVertical: 4,
    borderRadius: 999,
    borderWidth: 2,
    transform: [{ translateX: -18 }, { translateY: -14 }],
    maxWidth: 150,
  },
  pinText: {
    color: "#ffffff",
    fontSize: 11,
    ...bold("700"),
    fontVariant: ["tabular-nums"],
  },
  toolbar: {
    position: "absolute",
    top: 10,
    right: 10,
    gap: 6,
  },
  toolBtn: {
    width: 38,
    height: 38,
    borderRadius: 10,
    borderWidth: 1,
    alignItems: "center",
    justifyContent: "center",
  },
  attribution: {
    position: "absolute",
    right: 6,
    bottom: 6,
    backgroundColor: "rgba(255, 255, 255, 0.88)",
    paddingHorizontal: 7,
    paddingVertical: 2,
    borderRadius: 5,
  },
  attributionText: {
    color: "#1f2937",
    fontSize: 10,
    ...bold("600"),
  },
});
