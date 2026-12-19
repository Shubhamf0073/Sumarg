import { ScrollView } from "react-native";
import { useLang } from "../../src/i18n";
import { useSignOut } from "../../src/session/signOut";
import { Button, Section, s } from "../../src/ui/kit";

/** More (driver and attendant): sign out. The demo's profile screen comes with its mobile-screen task. */
export default function DriverMore() {
  useLang();
  const { signOut, leaving } = useSignOut();
  return (
    <ScrollView style={s.page} contentContainerStyle={s.pageBody}>
      <Section title="more.account" />
      <Button kind="danger" label="pin.signOut" busy={leaving} onPress={signOut} />
    </ScrollView>
  );
}
