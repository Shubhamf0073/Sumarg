import Ionicons from "@expo/vector-icons/Ionicons";
import { RefreshControl, ScrollView, StyleSheet, View } from "react-native";
import {
  useMarkStudentAnnouncementRead,
  useStudentHome,
  useStudentNotifications,
} from "../../src/api/student";
import { currentLang, initLang, LANG_NAMES, LANGS, t, useLang } from "../../src/i18n";
import { istDate, istTime } from "../../src/parent/format";
import { useSignOut } from "../../src/session/signOut";
import { bold } from "../../src/ui/font";
import {
  Button,
  Card,
  Chips,
  Empty,
  ErrorBanner,
  H,
  Line,
  Section,
  Skeleton,
  s,
  ThemePicker,
} from "../../src/ui/kit";
import { Text } from "../../src/ui/text";
import { useTheme } from "../../src/ui/theme";

/** Student Notices & Account tab: announcements, push history, language, appearance, sign out. */
export default function StudentNoticesScreen() {
  useLang();
  const theme = useTheme();
  const homeQ = useStudentHome(false);
  const notifsQ = useStudentNotifications();
  const markRead = useMarkStudentAnnouncementRead();
  const { signOut, leaving } = useSignOut();

  const announcements = homeQ.data?.announcements ?? [];
  const notifications = (notifsQ.data?.pages ?? []).flatMap((p) => p.items ?? []);
  const refreshing = homeQ.isRefetching || notifsQ.isRefetching;
  const hasAnyContent = Boolean(homeQ.data || notifsQ.data);
  const isError = homeQ.isError || notifsQ.isError;
  const err = homeQ.error ?? notifsQ.error;

  const refreshAll = () => {
    void homeQ.refetch();
    void notifsQ.refetch();
  };

  return (
    <ScrollView
      style={[s.page, { backgroundColor: theme.bg }]}
      contentContainerStyle={s.pageBody}
      refreshControl={
        <RefreshControl
          refreshing={refreshing}
          onRefresh={refreshAll}
          tintColor={theme.primaryInk}
          colors={[theme.primaryInk]}
        />
      }
    >
      {isError ? <ErrorBanner error={err} cached={hasAnyContent} onRetry={refreshAll} /> : null}
      {!hasAnyContent && (homeQ.isPending || notifsQ.isPending) ? <Skeleton /> : null}

      {announcements.length > 0 ? <Section title="home.announcements" /> : null}
      {announcements.map((a) => (
        <Card key={a.id} accent="amber">
          <View style={s.row}>
            <View style={[st.iconCircle, { backgroundColor: theme.amberSoft }]}>
              <Ionicons name="megaphone-outline" size={18} color={theme.amber} />
            </View>
            <View style={s.grow}>
              <H>{a.title}</H>
              <Text style={[st.dateText, { color: theme.muted }]}>
                {`${istDate(a.created_at)} · ${istTime(a.created_at)}`}
              </Text>
            </View>
          </View>
          <Line>{a.body}</Line>
          <Button
            compact
            kind="soft"
            icon="checkmark-done-outline"
            label="home.markRead"
            busy={markRead.isPending && markRead.variables === a.id}
            onPress={() => markRead.mutate(a.id)}
          />
        </Card>
      ))}

      <Section title="student.notices.recent" />
      {notifications.length === 0 ? (
        <Empty text="student.notices.empty" icon="notifications-off-outline" />
      ) : (
        notifications.map((n) => (
          <Card key={n.id}>
            <View style={st.notifHead}>
              <Text style={[st.notifTitle, { color: theme.ink }]}>{n.title}</Text>
              <Text style={[st.dateText, st.tabular, { color: theme.muted }]}>
                {`${istDate(n.at)} · ${istTime(n.at)}`}
              </Text>
            </View>
            <Line tone="sub">{n.body}</Line>
          </Card>
        ))
      )}

      {notifsQ.hasNextPage ? (
        <Button
          kind="outline"
          label="notif.more"
          busy={notifsQ.isFetchingNextPage}
          onPress={() => void notifsQ.fetchNextPage()}
        />
      ) : null}

      <Section title="more.language" />
      <Card>
        <Chips
          options={LANGS.map((l) => ({ value: l, label: LANG_NAMES[l] }))}
          value={currentLang()}
          onChange={(l) => initLang(l)}
        />
        <Text style={{ color: theme.sub, fontSize: 13 }}>{t("student.notices.langHint")}</Text>
      </Card>

      <Section title="more.appearance" />
      <Card>
        <ThemePicker />
      </Card>

      <Section title="more.account" />
      <Button
        kind="danger"
        icon="log-out-outline"
        label="pin.signOut"
        busy={leaving}
        onPress={signOut}
      />
    </ScrollView>
  );
}

const st = StyleSheet.create({
  tabular: { fontVariant: ["tabular-nums"] },
  iconCircle: {
    width: 34,
    height: 34,
    borderRadius: 10,
    alignItems: "center",
    justifyContent: "center",
  },
  notifHead: {
    flexDirection: "row",
    alignItems: "flex-start",
    justifyContent: "space-between",
    gap: 8,
  },
  notifTitle: { flex: 1, fontSize: 15, ...bold("700") },
  dateText: { fontSize: 12, marginTop: 2, flexShrink: 0 },
});
