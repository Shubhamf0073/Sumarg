import Ionicons from "@expo/vector-icons/Ionicons";
import { ScrollView, StyleSheet, View } from "react-native";
import { useInstitutionKind } from "../../src/features";
import { currentLang, initLang, LANG_NAMES, LANGS, tk, useLang } from "../../src/i18n";
import { useSignOut } from "../../src/session/signOut";
import { Button, Card, Chips, H, Section, s, ThemePicker } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";
import { useTheme } from "../../src/ui/theme";

/** More (school / transport office): the app is for alerts only; everything else stays on the portal. Sign out. */
export default function StaffMore() {
  useLang();
  const theme = useTheme();
  const kind = useInstitutionKind();
  const { signOut, leaving } = useSignOut();
  return (
    <ScrollView style={[s.page, { backgroundColor: theme.bg }]} contentContainerStyle={s.pageBody}>
      <Card accent="primary">
        <View style={s.row}>
          <View style={[st.iconCircle, { backgroundColor: theme.primarySoft }]}>
            <Ionicons name="information-circle-outline" size={20} color={theme.primaryInk} />
          </View>
          <View style={s.grow}>
            <H>{tk("inst.office", kind)}</H>
            <Text style={[s.line, { color: theme.ink }]}>{tk("staff.portalHint", kind)}</Text>
          </View>
        </View>
      </Card>

      <Section title="more.language" />
      <Card>
        <Chips
          options={LANGS.map((l) => ({ value: l, label: LANG_NAMES[l] }))}
          value={currentLang()}
          onChange={(l) => initLang(l)}
        />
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
  iconCircle: {
    width: 38,
    height: 38,
    borderRadius: 10,
    alignItems: "center",
    justifyContent: "center",
  },
});
