import Ionicons from "@expo/vector-icons/Ionicons";
import {
  type ComponentProps,
  type ReactNode,
  useContext,
  useEffect,
  useRef,
  useState,
} from "react";
import {
  ActivityIndicator,
  Animated,
  Image,
  type ImageURISource,
  Modal,
  Pressable,
  RefreshControl,
  ScrollView,
  StyleSheet,
  View,
} from "react-native";
import { SafeAreaInsetsContext } from "react-native-safe-area-context";
import { ApiError, photoSource } from "../api/parent";
import { type StringKey, t } from "../i18n";
import { errorKey } from "../parent/format";
import { bold } from "./font";
import { Text } from "./text";
import { type Tone, toneColors, toneFg, useTheme, useThemeMode } from "./theme";

export type IoniconName = ComponentProps<typeof Ionicons>["name"];

/** Skip looping and entrance animations under Jest so tests never leave open timer handles. */
const IS_TEST = typeof process !== "undefined" && Boolean(process.env?.JEST_WORKER_ID);

function usePressScale() {
  const scale = useRef(new Animated.Value(1)).current;
  useEffect(() => () => scale.stopAnimation(), [scale]);
  const onPressIn = () => {
    if (IS_TEST) return;
    Animated.spring(scale, {
      toValue: 0.97,
      speed: 44,
      bounciness: 0,
      useNativeDriver: true,
    }).start();
  };
  const onPressOut = () => {
    if (IS_TEST) return;
    Animated.spring(scale, {
      toValue: 1,
      speed: 40,
      bounciness: 0,
      useNativeDriver: true,
    }).start();
  };
  return { scale, onPressIn, onPressOut };
}

/**
 * Legacy light palette kept for backward compatibility. Prefer `useTheme()` in all components so light/dark mode
 * switches cleanly.
 */
export const C = {
  bg: "#20309A",
  card: "#2536A8",
  ink: "#FFFFFF",
  sub: "rgba(255, 255, 255, 0.74)",
  line: "rgba(255, 255, 255, 0.22)",
  blue: "#FFFFFF",
  green: "#4ADE80",
  amber: "#FBBF24",
  red: "#FF9499",
};

type QueryLike = {
  isPending: boolean;
  isError: boolean;
  error: unknown;
  isRefetching: boolean;
  refetch: () => unknown;
};

/** Scrolling page with pull-to-refresh, structured skeleton while loading, and offline banner over cached data. */
export function Page({
  q,
  hasData,
  children,
}: {
  q: QueryLike;
  hasData: boolean;
  children: ReactNode;
}) {
  const theme = useTheme();
  return (
    <ScrollView
      testID="page-scroll"
      style={[s.page, { backgroundColor: theme.bg }]}
      contentContainerStyle={s.pageBody}
      refreshControl={
        <RefreshControl
          refreshing={q.isRefetching}
          onRefresh={() => void q.refetch()}
          tintColor={theme.primaryInk}
          colors={[theme.primaryInk]}
        />
      }
    >
      {q.isError ? (
        <ErrorBanner error={q.error} cached={hasData} onRetry={() => void q.refetch()} />
      ) : null}
      {!hasData && q.isPending ? <Skeleton /> : null}
      {hasData ? children : null}
    </ScrollView>
  );
}

export function ErrorBanner({
  error,
  cached,
  onRetry,
}: {
  error: unknown;
  cached: boolean;
  onRetry?: () => void;
}) {
  const theme = useTheme();
  const opacity = useRef(new Animated.Value(IS_TEST ? 1 : 0)).current;
  useEffect(() => {
    if (IS_TEST) return;
    const anim = Animated.timing(opacity, {
      toValue: 1,
      duration: 180,
      useNativeDriver: true,
    });
    anim.start();
    return () => anim.stop();
  }, [opacity]);
  const code = error instanceof ApiError ? error.code : undefined;
  const offline = !(error instanceof ApiError) || error.status === 0 || error.status >= 500;
  const palette = offline ? toneColors(theme, "amber") : toneColors(theme, "red");
  return (
    <Animated.View
      style={[
        s.banner,
        {
          backgroundColor: palette.bg,
          borderColor: palette.fg,
          opacity,
        },
      ]}
    >
      <View style={s.bannerRow}>
        <Ionicons
          name={offline ? "cloud-offline-outline" : "alert-circle-outline"}
          size={20}
          color={palette.fg}
        />
        <Text style={[s.bannerText, { color: theme.ink }]}>
          {offline ? t(cached ? "common.offlineCached" : "common.offline") : t(errorKey(code))}
        </Text>
      </View>
      {onRetry ? (
        <Pressable
          accessibilityRole="button"
          onPress={onRetry}
          style={({ pressed }) => [
            s.retryBtn,
            { borderColor: palette.fg, backgroundColor: theme.surface },
            pressed && s.pressed,
          ]}
        >
          <Ionicons name="refresh-outline" size={16} color={palette.fg} />
          <Text style={[s.retryText, { color: palette.fg }]}>{t("common.retry")}</Text>
        </Pressable>
      ) : null}
    </Animated.View>
  );
}

export function Skeleton() {
  const theme = useTheme();
  const breath = useRef(new Animated.Value(IS_TEST ? 0.72 : 0.45)).current;
  useEffect(() => {
    if (IS_TEST) return;
    const loop = Animated.loop(
      Animated.sequence([
        Animated.timing(breath, { toValue: 0.9, duration: 850, useNativeDriver: true }),
        Animated.timing(breath, { toValue: 0.45, duration: 850, useNativeDriver: true }),
      ]),
    );
    loop.start();
    return () => loop.stop();
  }, [breath]);
  return (
    <View style={{ gap: 12 }}>
      {[0, 1, 2].map((i) => (
        <View
          key={i}
          style={[
            s.card,
            s.skeletonCard,
            { backgroundColor: theme.surface, borderColor: theme.border },
          ]}
        >
          <View style={s.row}>
            <Animated.View
              style={[s.skelCircle, { backgroundColor: theme.surfaceSubtle, opacity: breath }]}
            />
            <View style={{ flex: 1, gap: 8 }}>
              <Animated.View
                style={[
                  s.skelLine,
                  { width: "58%", backgroundColor: theme.surfaceSubtle, opacity: breath },
                ]}
              />
              <Animated.View
                style={[
                  s.skelLineSm,
                  { width: "36%", backgroundColor: theme.surfaceSubtle, opacity: breath },
                ]}
              />
            </View>
          </View>
          <Animated.View
            style={[
              s.skelLineSm,
              { width: "92%", backgroundColor: theme.surfaceSubtle, opacity: breath },
            ]}
          />
          <Animated.View
            style={[
              s.skelLineSm,
              { width: "74%", backgroundColor: theme.surfaceSubtle, opacity: breath },
            ]}
          />
        </View>
      ))}
    </View>
  );
}

export function Card({
  children,
  onPress,
  accent,
  highlight,
}: {
  children: ReactNode;
  onPress?: () => void;
  accent?: Tone;
  highlight?: boolean;
}) {
  const theme = useTheme();
  const { scale, onPressIn, onPressOut } = usePressScale();
  const accentColor = accent ? toneColors(theme, accent).fg : undefined;
  const cardStyle = [
    s.card,
    {
      backgroundColor: theme.surface,
      borderColor: highlight ? theme.primary : theme.border,
      borderTopColor: highlight ? theme.primary : theme.cardTopEdge,
      borderWidth: highlight ? 1.5 : 1,
    },
    accentColor ? { borderLeftWidth: 2.5, borderLeftColor: accentColor } : null,
  ];
  if (!onPress) return <View style={cardStyle}>{children}</View>;
  return (
    <Animated.View style={{ transform: [{ scale }] }}>
      <Pressable
        accessibilityRole="button"
        style={({ pressed }) => [...cardStyle, pressed && s.pressed]}
        onPress={onPress}
        onPressIn={onPressIn}
        onPressOut={onPressOut}
      >
        {children}
      </Pressable>
    </Animated.View>
  );
}

export function H({ children }: { children: ReactNode }) {
  const theme = useTheme();
  return <Text style={[s.h, { color: theme.ink }]}>{children}</Text>;
}

export function Section({ title }: { title: StringKey }) {
  const theme = useTheme();
  return <Text style={[s.section, { color: theme.muted }]}>{t(title)}</Text>;
}

export function Line({
  children,
  tone,
  time,
}: {
  children: ReactNode;
  tone?: keyof typeof C | Tone;
  time?: boolean;
}) {
  const theme = useTheme();
  const color = tone ? toneFg(theme, tone) : theme.ink;
  return <Text style={[s.line, { color }, time ? s.time : null]}>{children}</Text>;
}

export function Empty({
  text,
  icon = "information-circle-outline",
}: {
  text: StringKey;
  icon?: IoniconName;
}) {
  const theme = useTheme();
  return (
    <View style={[s.emptyWrap, { backgroundColor: theme.surface, borderColor: theme.border }]}>
      <View style={[s.emptyIcon, { backgroundColor: theme.surfaceSubtle }]}>
        <Ionicons name={icon} size={24} color={theme.muted} />
      </View>
      <Text style={[s.empty, { color: theme.sub }]}>{t(text)}</Text>
    </View>
  );
}

export function Button({
  label,
  onPress,
  busy,
  kind = "primary",
  disabled,
  icon,
  compact,
}: {
  label: StringKey;
  onPress: () => void;
  busy?: boolean;
  kind?: "primary" | "soft" | "outline" | "danger";
  disabled?: boolean;
  icon?: IoniconName;
  compact?: boolean;
}) {
  const theme = useTheme();
  const { scale, onPressIn, onPressOut } = usePressScale();
  const off = Boolean(busy || disabled);

  const bg =
    kind === "primary"
      ? theme.primary
      : kind === "danger"
        ? theme.dangerBg
        : kind === "soft"
          ? theme.primarySoft
          : "transparent";
  const fg =
    kind === "primary"
      ? theme.primaryOnFill
      : kind === "danger"
        ? theme.dangerOnFill
        : theme.primaryInk;
  const borderColor =
    kind === "outline" ? theme.border : kind === "soft" ? "transparent" : "transparent";

  return (
    <Animated.View style={{ transform: [{ scale }] }}>
      <Pressable
        accessibilityRole="button"
        accessibilityLabel={t(label)}
        disabled={off}
        onPress={onPress}
        onPressIn={off ? undefined : onPressIn}
        onPressOut={off ? undefined : onPressOut}
        style={({ pressed }) => [
          s.button,
          compact && s.buttonCompact,
          {
            backgroundColor: bg,
            borderColor,
            borderWidth: kind === "outline" ? 1 : 0,
          },
          off && s.buttonOff,
          pressed && !off && s.pressedBtn,
        ]}
      >
        {busy ? (
          <ActivityIndicator color={fg} />
        ) : (
          <View style={s.buttonInner}>
            {icon ? <Ionicons name={icon} size={18} color={fg} /> : null}
            <Text style={[s.buttonText, compact && s.buttonTextCompact, { color: fg }]}>
              {t(label)}
            </Text>
          </View>
        )}
      </Pressable>
    </Animated.View>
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
  const theme = useTheme();
  return (
    <View style={s.chips}>
      {options.map((o) => {
        const on = o.value === value;
        return (
          <Pressable
            key={o.value}
            accessibilityRole="radio"
            accessibilityState={{ selected: on }}
            onPress={() => onChange(o.value)}
            style={({ pressed }) => [
              s.chip,
              {
                borderColor: on ? theme.primary : theme.border,
                backgroundColor: on ? theme.primary : theme.surfaceSubtle,
              },
              pressed && s.pressed,
            ]}
          >
            <Text
              style={[
                s.chipText,
                { color: on ? theme.primaryOnFill : theme.ink },
                on ? bold("600") : bold("400"),
              ]}
            >
              {o.label}
            </Text>
          </Pressable>
        );
      })}
    </View>
  );
}

/** Compact status badge with optional leading icon or pulsing live dot. Always receives plain string `label`. */
export function StatusPill({
  label,
  tone = "neutral",
  icon,
  pulse = false,
}: {
  label: string;
  tone?: Tone;
  icon?: IoniconName;
  pulse?: boolean;
}) {
  const theme = useTheme();
  const c = toneColors(theme, tone);
  const dotOpacity = useRef(new Animated.Value(1)).current;
  useEffect(() => {
    if (!pulse || IS_TEST) {
      dotOpacity.setValue(1);
      return;
    }
    const loop = Animated.loop(
      Animated.sequence([
        Animated.timing(dotOpacity, { toValue: 0.35, duration: 900, useNativeDriver: true }),
        Animated.timing(dotOpacity, { toValue: 1, duration: 900, useNativeDriver: true }),
      ]),
    );
    loop.start();
    return () => {
      loop.stop();
      dotOpacity.setValue(1);
    };
  }, [pulse, dotOpacity]);
  return (
    <View style={[s.pill, { backgroundColor: c.bg }]}>
      {pulse ? (
        <Animated.View
          style={[
            s.pillDot,
            { backgroundColor: c.fg, opacity: dotOpacity },
          ]}
        />
      ) : null}
      {icon ? <Ionicons name={icon} size={13} color={c.fg} /> : null}
      <Text style={[s.pillText, { color: c.fg }]}>{label}</Text>
    </View>
  );
}

function initialsOf(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  const first = parts[0];
  if (!first) return "?";
  const last = parts[parts.length - 1];
  if (parts.length === 1 || !last) return first.slice(0, 2).toUpperCase();
  return `${first[0] ?? ""}${last[0] ?? ""}`.toUpperCase();
}

/** Circular initials avatar for children and guardians. */
export function Avatar({
  name,
  tone = "primary",
  size = 44,
}: {
  name: string;
  tone?: Tone;
  size?: number;
}) {
  const theme = useTheme();
  const c = toneColors(theme, tone);
  return (
    <View
      accessibilityElementsHidden
      importantForAccessibility="no-hide-descendants"
      style={[
        s.avatar,
        {
          width: size,
          height: size,
          borderRadius: size / 2,
          backgroundColor: c.bg,
          borderColor: theme.border,
        },
      ]}
    >
      <Text
        style={[s.avatarText, { color: c.fg, fontSize: Math.max(13, Math.round(size * 0.36)) }]}
      >
        {initialsOf(name)}
      </Text>
    </View>
  );
}

/** Equal-width segmented control (e.g. Active/Resolved, OK/Problem, System/Light/Dark). */
export function Segmented<T extends string>({
  options,
  value,
  onChange,
  compact,
}: {
  options: readonly { value: T; label: string; tone?: Tone }[];
  value: T;
  onChange: (v: T) => void;
  compact?: boolean;
}) {
  const theme = useTheme();
  return (
    <View
      style={[s.segmented, { backgroundColor: theme.surfaceSubtle, borderColor: theme.border }]}
    >
      {options.map((o) => {
        const on = o.value === value;
        const activeTone = o.tone ? toneColors(theme, o.tone) : null;
        return (
          <Pressable
            key={o.value}
            accessibilityRole="radio"
            accessibilityState={{ selected: on }}
            onPress={() => onChange(o.value)}
            style={({ pressed }) => [
              s.segItem,
              compact && s.segItemCompact,
              on && {
                backgroundColor: activeTone ? activeTone.bg : theme.surface,
                borderColor: activeTone ? activeTone.fg : theme.border,
                borderWidth: 1,
              },
              pressed && s.pressed,
            ]}
          >
            <Text
              numberOfLines={1}
              style={[
                s.segText,
                {
                  color: on ? (activeTone ? activeTone.fg : theme.ink) : theme.sub,
                },
                on ? bold("700") : bold("600"),
              ]}
            >
              {o.label}
            </Text>
          </Pressable>
        );
      })}
    </View>
  );
}

/** Tappable or static row with leading icon badge, title, optional subtitle, and trailing label/chevron. */
export function ListRow({
  icon,
  title,
  subtitle,
  trailing,
  onPress,
  danger,
}: {
  icon: IoniconName;
  title: string;
  subtitle?: string;
  trailing?: string;
  onPress?: () => void;
  danger?: boolean;
}) {
  const theme = useTheme();
  const palette = danger ? toneColors(theme, "red") : toneColors(theme, "primary");
  const content = (
    <View style={s.listRow}>
      <View style={[s.listIcon, { backgroundColor: palette.bg }]}>
        <Ionicons name={icon} size={20} color={palette.fg} />
      </View>
      <View style={s.grow}>
        <Text style={[s.listTitle, { color: danger ? theme.red : theme.ink }]}>{title}</Text>
        {subtitle ? <Text style={[s.listSub, { color: theme.sub }]}>{subtitle}</Text> : null}
      </View>
      {trailing ? <Text style={[s.listTrailing, { color: theme.muted }]}>{trailing}</Text> : null}
      {onPress ? <Ionicons name="chevron-forward" size={18} color={theme.muted} /> : null}
    </View>
  );
  if (!onPress) return content;
  return (
    <Pressable
      accessibilityRole="button"
      onPress={onPress}
      style={({ pressed }) => [pressed && s.pressed]}
    >
      {content}
    </Pressable>
  );
}

/** Horizontal stat summary bar (used for driver/attendant trip tallies). */
export function StatBar({
  items,
}: {
  items: readonly { label: string; value: number | string; tone?: Tone }[];
}) {
  const theme = useTheme();
  return (
    <View style={[s.statBar, { backgroundColor: theme.surfaceSubtle, borderColor: theme.border }]}>
      {items.map((item, idx) => {
        const valColor = item.tone ? toneColors(theme, item.tone).fg : theme.ink;
        return (
          <View
            key={item.label}
            style={[s.statItem, idx > 0 && { borderLeftWidth: 1, borderLeftColor: theme.border }]}
          >
            <Text style={[s.statValue, { color: valColor }]}>{String(item.value)}</Text>
            <Text numberOfLines={1} style={[s.statLabel, { color: theme.sub }]}>
              {item.label}
            </Text>
          </View>
        );
      })}
    </View>
  );
}

/** Appearance selector: System / Light / Dark. */
export function ThemePicker() {
  const { mode, setMode } = useThemeMode();
  return (
    <Segmented
      options={[
        { value: "system", label: t("more.themeSystem") },
        { value: "light", label: t("more.themeLight") },
        { value: "dark", label: t("more.themeDark") },
      ]}
      value={mode}
      onChange={setMode}
    />
  );
}

/** "View photo" link that opens the boarding photo full screen (authorised request; Nginx serves it). */
export function PhotoLink({ boardingId }: { boardingId: number }) {
  const theme = useTheme();
  const insets = useContext(SafeAreaInsetsContext) ?? { top: 0, bottom: 0, left: 0, right: 0 };
  const [src, setSrc] = useState<ImageURISource | null>(null);
  const [failed, setFailed] = useState(false);
  const [open, setOpen] = useState(false);
  useEffect(() => {
    if (!open || src) return;
    void photoSource(boardingId).then(setSrc);
  }, [open, src, boardingId]);
  return (
    <>
      <Pressable
        style={({ pressed }) => [s.link, s.linkRow, pressed && s.pressed]}
        onPress={() => setOpen(true)}
        accessibilityRole="button"
      >
        <Ionicons name="image-outline" size={16} color={theme.primaryInk} />
        <Text style={[s.linkText, { color: theme.primaryInk }]}>{t("child.viewPhoto")}</Text>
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
          <Pressable
            style={({ pressed }) => [
              s.photoClose,
              { bottom: Math.max(24, insets.bottom + 16) },
              pressed && s.pressed,
            ]}
            onPress={() => setOpen(false)}
            accessibilityRole="button"
          >
            <Ionicons name="close" size={18} color="#FFFFFF" />
            <Text style={[s.buttonText, { color: "#FFFFFF" }]}>{t("common.close")}</Text>
          </Pressable>
        </View>
      </Modal>
    </>
  );
}

export const s = StyleSheet.create({
  page: { flex: 1, backgroundColor: C.bg },
  pageBody: { padding: 16, gap: 12, paddingBottom: 32 },
  card: {
    backgroundColor: C.card,
    borderRadius: 14,
    padding: 16,
    gap: 8,
    borderWidth: 1,
    borderColor: C.line,
  },
  pressed: { opacity: 0.72 },
  pressedBtn: { opacity: 0.85 },
  skeletonCard: { gap: 12 },
  skelCircle: { width: 44, height: 44, borderRadius: 22 },
  skelLine: { height: 14, borderRadius: 7 },
  skelLineSm: { height: 11, borderRadius: 6 },
  h: { fontSize: 17, ...bold("700"), color: C.ink },
  section: {
    fontSize: 12,
    ...bold("700"),
    color: C.sub,
    marginTop: 10,
    letterSpacing: 0.6,
    textTransform: "uppercase",
  },
  line: { fontSize: 15, color: C.ink, ...bold("400"), lineHeight: 21 },
  /** A time beside a growing title: never squeezed, the title wraps instead. */
  time: { flexShrink: 0 },
  emptyWrap: {
    borderRadius: 16,
    borderWidth: 1,
    paddingVertical: 28,
    paddingHorizontal: 20,
    alignItems: "center",
    gap: 10,
  },
  emptyIcon: {
    width: 48,
    height: 48,
    borderRadius: 24,
    alignItems: "center",
    justifyContent: "center",
  },
  empty: { fontSize: 15, color: C.sub, textAlign: "center", lineHeight: 21 },
  row: { flexDirection: "row", alignItems: "center", gap: 10 },
  grow: { flex: 1 },
  banner: {
    borderRadius: 12,
    borderWidth: 1,
    padding: 12,
    gap: 10,
  },
  bannerRow: { flexDirection: "row", alignItems: "center", gap: 10 },
  bannerText: { flex: 1, color: C.ink, fontSize: 14, ...bold("600"), lineHeight: 19 },
  retryBtn: {
    alignSelf: "flex-start",
    minHeight: 40,
    paddingHorizontal: 14,
    borderRadius: 10,
    borderWidth: 1,
    flexDirection: "row",
    alignItems: "center",
    gap: 6,
  },
  retryText: { fontSize: 14, ...bold("600") },
  button: {
    minHeight: 50,
    borderRadius: 12,
    backgroundColor: C.blue,
    alignItems: "center",
    justifyContent: "center",
    paddingHorizontal: 16,
  },
  buttonCompact: {
    minHeight: 48,
    paddingHorizontal: 12,
  },
  buttonInner: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "center",
    gap: 8,
  },
  buttonOff: { opacity: 0.45 },
  buttonText: { color: "#FFFFFF", fontSize: 15, ...bold("600") },
  buttonTextCompact: { fontSize: 14 },
  chips: { flexDirection: "row", flexWrap: "wrap", gap: 8 },
  chip: {
    minHeight: 48,
    paddingHorizontal: 14,
    borderRadius: 24,
    borderWidth: 1,
    borderColor: C.line,
    backgroundColor: C.card,
    justifyContent: "center",
  },
  chipText: { fontSize: 14, color: C.ink, ...bold("400") },
  pill: {
    flexDirection: "row",
    alignItems: "center",
    gap: 5,
    paddingHorizontal: 10,
    paddingVertical: 5,
    borderRadius: 999,
    alignSelf: "flex-start",
  },
  pillDot: {
    width: 6,
    height: 6,
    borderRadius: 3,
  },
  pillText: { fontSize: 12, ...bold("700") },
  avatar: {
    alignItems: "center",
    justifyContent: "center",
    borderWidth: 1,
  },
  avatarText: { ...bold("700") },
  segmented: {
    flexDirection: "row",
    borderRadius: 12,
    borderWidth: 1,
    padding: 3,
    gap: 3,
  },
  segItem: {
    flex: 1,
    minHeight: 44,
    borderRadius: 9,
    alignItems: "center",
    justifyContent: "center",
    paddingHorizontal: 8,
  },
  segItemCompact: {
    minHeight: 40,
    paddingHorizontal: 6,
  },
  segText: { fontSize: 13 },
  listRow: {
    flexDirection: "row",
    alignItems: "center",
    gap: 12,
    minHeight: 48,
  },
  listIcon: {
    width: 38,
    height: 38,
    borderRadius: 10,
    alignItems: "center",
    justifyContent: "center",
  },
  listTitle: { fontSize: 15, ...bold("600") },
  listSub: { fontSize: 13, marginTop: 1 },
  listTrailing: { fontSize: 13, ...bold("600") },
  statBar: {
    flexDirection: "row",
    borderRadius: 12,
    borderWidth: 1,
    overflow: "hidden",
  },
  statItem: {
    flex: 1,
    alignItems: "center",
    justifyContent: "center",
    paddingVertical: 10,
    paddingHorizontal: 4,
    gap: 2,
  },
  statValue: { fontSize: 18, ...bold("800") },
  statLabel: { fontSize: 11, ...bold("600") },
  input: {
    minHeight: 50,
    borderWidth: 1,
    borderColor: C.line,
    borderRadius: 12,
    paddingHorizontal: 14,
    paddingVertical: 10,
    fontSize: 16,
    color: C.ink,
    backgroundColor: C.card,
  },
  label: { fontSize: 14, ...bold("600"), color: C.sub, marginTop: 6 },
  error: { color: C.red, fontSize: 14, ...bold("600") },
  ok: { color: C.green, fontSize: 14, ...bold("600") },
  link: { minHeight: 48, justifyContent: "center" },
  linkRow: { flexDirection: "row", alignItems: "center", justifyContent: "flex-start", gap: 6 },
  linkText: { color: C.blue, fontSize: 15, ...bold("600") },
  photoBox: { flex: 1, backgroundColor: "#000", alignItems: "center", justifyContent: "center" },
  photo: { width: "100%", height: "80%" },
  photoGone: { color: "#fff", fontSize: 16, padding: 24, textAlign: "center" },
  photoClose: {
    position: "absolute",
    minHeight: 50,
    minWidth: 132,
    paddingHorizontal: 20,
    borderRadius: 12,
    backgroundColor: "#131826",
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "center",
    gap: 6,
  },
});
