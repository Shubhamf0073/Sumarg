import { ScrollView } from "react-native";
import { t, useLang } from "../../src/i18n";
import { useSignOut } from "../../src/session/signOut";
import { Button, Card, Section, s } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";

/** More (school office): the app is for alerts only; everything else stays on the portal. Sign out. */
export default function StaffMore() {
  useLang();
  const { signOut, leaving } = useSignOut();
  return (
    <ScrollView style={s.page} contentContainerStyle={s.pageBody}>
      <Card>
        <Text style={s.line}>{t("staff.portalHint")}</Text>
      </Card>
      <Section title="more.account" />
      <Button kind="danger" label="pin.signOut" busy={leaving} onPress={signOut} />
    </ScrollView>
  );
}
