import { ScrollView } from "react-native";
import { currentLang, initLang, LANG_NAMES, LANGS, useLang } from "../../src/i18n";
import { useSignOut } from "../../src/session/signOut";
import { Button, Card, Chips, Section, s, ThemePicker } from "../../src/ui/kit";
import { useTheme } from "../../src/ui/theme";

/** More (driver and attendant): language, appearance, sign out. */
export default function DriverMore() {
  useLang();
  const theme = useTheme();
  const { signOut, leaving } = useSignOut();
  return (
    <ScrollView style={[s.page, { backgroundColor: theme.bg }]} contentContainerStyle={s.pageBody}>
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
