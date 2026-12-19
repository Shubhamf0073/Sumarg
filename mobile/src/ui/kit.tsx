import { type ReactNode, useEffect, useState } from "react";
import {
  ActivityIndicator,
  Image,
  type ImageURISource,
  Modal,
  Pressable,
  RefreshControl,
  ScrollView,
  StyleSheet,
  View,
} from "react-native";
import { ApiError, photoSource } from "../api/parent";
import { type StringKey, t } from "../i18n";
import { errorKey } from "../parent/format";
import { bold } from "./font";
import { Text } from "./text";

/**
 * Parent screen building blocks. Colours are explicit on every surface so screens read the same in light and dark
 * mode; tap targets are at least 48 px; nothing is wider than a 360 px phone needs.
 */
export const C = {
  bg: "#f1f5f9",
  card: "#ffffff",
  ink: "#0f172a",
  sub: "#475569",
  line: "#e2e8f0",
  blue: "#1d4ed8",
  green: "#15803d",
  amber: "#b45309",
  red: "#b91c1c",
};

type QueryLike = {
  isPending: boolean;
  isError: boolean;
  error: unknown;
  isRefetching: boolean;
  refetch: () => unknown;
};

/** Scrolling page with pull-to-refresh, a skeleton while the first load runs and an offline banner over cached data. */
export function Page({
  q,
  hasData,
  children,
}: {
  q: QueryLike;
  hasData: boolean;
  children: ReactNode;
}) {
  return (
    <ScrollView
      style={s.page}
      contentContainerStyle={s.pageBody}
      refreshControl={
        <RefreshControl refreshing={q.isRefetching} onRefresh={() => void q.refetch()} />
      }
    >
      {q.isError ? <ErrorBanner error={q.error} cached={hasData} /> : null}
      {!hasData && q.isPending ? <Skeleton /> : null}
      {hasData ? children : null}
    </ScrollView>
  );
}

export function ErrorBanner({ error, cached }: { error: unknown; cached: boolean }) {
  const code = error instanceof ApiError ? error.code : undefined;
  const offline = !(error instanceof ApiError) || error.status === 0 || error.status >= 500;
  return (
    <View style={[s.banner, offline ? s.bannerOffline : s.bannerError]}>
      <Text style={s.bannerText}>
        {offline ? t(cached ? "common.offlineCached" : "common.offline") : t(errorKey(code))}
      </Text>
    </View>
  );
}

export function Skeleton() {
  return (
    <View style={{ gap: 12 }}>
      {[0, 1, 2].map((i) => (
        <View key={i} style={[s.card, s.skeleton]} />
      ))}
    </View>
  );
}

export function Card({ children, onPress }: { children: ReactNode; onPress?: () => void }) {
  if (!onPress) return <View style={s.card}>{children}</View>;
  return (
    <Pressable style={({ pressed }) => [s.card, pressed && s.pressed]} onPress={onPress}>
      {children}
    </Pressable>
  );
}

export function H({ children }: { children: ReactNode }) {
  return <Text style={s.h}>{children}</Text>;
}

export function Section({ title }: { title: StringKey }) {
  return <Text style={s.section}>{t(title)}</Text>;
}

export function Line({
  children,
  tone,
  time,
}: {
  children: ReactNode;
  tone?: keyof typeof C;
  time?: boolean;
}) {
  return (
    <Text style={[s.line, tone ? { color: C[tone] } : null, time ? s.time : null]}>{children}</Text>
  );
}

export function Empty({ text }: { text: StringKey }) {
  return <Text style={s.empty}>{t(text)}</Text>;
}

export function Button({
  label,
  onPress,
  busy,
  kind = "primary",
  disabled,
}: {
  label: StringKey;
  onPress: () => void;
  busy?: boolean;
  kind?: "primary" | "soft" | "danger";
  disabled?: boolean;
}) {
  const off = busy || disabled;
  return (
    <Pressable
      accessibilityRole="button"
      disabled={off}
      onPress={onPress}
      style={[
        s.button,
        kind === "soft" && s.buttonSoft,
        kind === "danger" && s.buttonDanger,
        off && s.buttonOff,
      ]}
    >
      {busy ? (
        <ActivityIndicator color={kind === "soft" ? C.blue : "#fff"} />
      ) : (
        <Text style={[s.buttonText, kind === "soft" && { color: C.blue }]}>{t(label)}</Text>
      )}
    </Pressable>
  );
}

/** Choice chips (direction, kind, language): each at least 48 px high. */
export function Chips<T extends string>({
  options,
  value,
  onChange,
}: {
  options: readonly { value: T; label: string }[];
  value: T | null;
  onChange: (v: T) => void;
}) {
  return (
    <View style={s.chips}>
      {options.map((o) => (
        <Pressable
          key={o.value}
          accessibilityRole="radio"
          accessibilityState={{ selected: o.value === value }}
          onPress={() => onChange(o.value)}
          style={[s.chip, o.value === value && s.chipOn]}
        >
          <Text style={[s.chipText, o.value === value && s.chipTextOn]}>{o.label}</Text>
        </Pressable>
      ))}
    </View>
  );
}

/** "View photo" link that opens the boarding photo full screen (authorised request; Nginx serves it). */
export function PhotoLink({ boardingId }: { boardingId: number }) {
  const [src, setSrc] = useState<ImageURISource | null>(null);
  const [failed, setFailed] = useState(false);
  const [open, setOpen] = useState(false);
  useEffect(() => {
    if (!open || src) return;
    void photoSource(boardingId).then(setSrc);
  }, [open, src, boardingId]);
  return (
    <>
      <Pressable style={s.link} onPress={() => setOpen(true)} accessibilityRole="button">
        <Text style={s.linkText}>{t("child.viewPhoto")}</Text>
      </Pressable>
      <Modal visible={open} animationType="fade" onRequestClose={() => setOpen(false)}>
        <View style={s.photoBox}>
          {failed ? (
            <Text style={s.photoGone}>{t("child.photoGone")}</Text>
          ) : src ? (
            <Image
              source={src}
              style={s.photo}
              resizeMode="contain"
              onError={() => setFailed(true)}
            />
          ) : (
            <ActivityIndicator color="#fff" />
          )}
          <Pressable style={s.photoClose} onPress={() => setOpen(false)} accessibilityRole="button">
            <Text style={s.buttonText}>{t("common.close")}</Text>
          </Pressable>
        </View>
      </Modal>
    </>
  );
}

export const s = StyleSheet.create({
  page: { flex: 1, backgroundColor: C.bg },
  pageBody: { padding: 16, gap: 12, paddingBottom: 32 },
  card: { backgroundColor: C.card, borderRadius: 14, padding: 14, gap: 6 },
  pressed: { opacity: 0.7 },
  skeleton: { height: 96, backgroundColor: "#e2e8f0" },
  h: { fontSize: 18, ...bold("700"), color: C.ink },
  section: {
    fontSize: 13,
    ...bold("700"),
    color: C.sub,
    marginTop: 8,
    textTransform: "uppercase",
  },
  line: { fontSize: 15, color: C.ink, ...bold("400") },
  /** A time beside a growing title: never squeezed, the title wraps instead. */
  time: { flexShrink: 0 },
  empty: { fontSize: 15, color: C.sub, textAlign: "center", paddingVertical: 24 },
  row: { flexDirection: "row", alignItems: "center", gap: 8 },
  grow: { flex: 1 },
  banner: { borderRadius: 10, padding: 12 },
  bannerOffline: { backgroundColor: "#fef3c7" },
  bannerError: { backgroundColor: "#fee2e2" },
  bannerText: { color: C.ink, fontSize: 14 },
  button: {
    minHeight: 50,
    borderRadius: 10,
    backgroundColor: C.blue,
    alignItems: "center",
    justifyContent: "center",
    paddingHorizontal: 16,
  },
  buttonSoft: { backgroundColor: "#dbeafe" },
  buttonDanger: { backgroundColor: C.red },
  buttonOff: { opacity: 0.5 },
  buttonText: { color: "#ffffff", fontSize: 16, ...bold("600") },
  chips: { flexDirection: "row", flexWrap: "wrap", gap: 8 },
  chip: {
    minHeight: 48,
    paddingHorizontal: 14,
    borderRadius: 24,
    borderWidth: 1,
    borderColor: "#cbd5e1",
    backgroundColor: C.card,
    justifyContent: "center",
  },
  chipOn: { backgroundColor: C.blue, borderColor: C.blue },
  chipText: { fontSize: 15, color: C.ink, ...bold("400") },
  chipTextOn: { color: "#ffffff", ...bold("600") },
  input: {
    minHeight: 50,
    borderWidth: 1,
    borderColor: "#cbd5e1",
    borderRadius: 10,
    paddingHorizontal: 12,
    paddingVertical: 10,
    fontSize: 16,
    color: C.ink,
    backgroundColor: C.card,
  },
  label: { fontSize: 14, ...bold("600"), color: "#334155", marginTop: 8 },
  error: { color: C.red, fontSize: 14 },
  ok: { color: C.green, fontSize: 14 },
  link: { minHeight: 48, justifyContent: "center" },
  linkText: { color: C.blue, fontSize: 15, ...bold("600") },
  photoBox: { flex: 1, backgroundColor: "#000", alignItems: "center", justifyContent: "center" },
  photo: { width: "100%", height: "80%" },
  photoGone: { color: "#fff", fontSize: 16, padding: 24, textAlign: "center" },
  photoClose: {
    position: "absolute",
    bottom: 40,
    minHeight: 50,
    minWidth: 120,
    borderRadius: 10,
    backgroundColor: "#334155",
    alignItems: "center",
    justifyContent: "center",
  },
});
