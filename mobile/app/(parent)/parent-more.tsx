import { router } from "expo-router";
import { ApiError, useHome, useSetLanguage } from "../../src/api/parent";
import { currentLang, LANG_NAMES, LANGS, t, useLang } from "../../src/i18n";
import { errorKey } from "../../src/parent/format";
import { useSignOut } from "../../src/session/signOut";
import { Button, Card, Chips, ListRow, Page, Section, s, ThemePicker } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";
import { useTheme } from "../../src/ui/theme";

/** More: language (app + push), appearance, requests, sign out. */
export default function ParentMore() {
  useLang();
  const theme = useTheme();
  const home = useHome();
  const setLang = useSetLanguage();
  const { signOut, leaving } = useSignOut();
  const code = setLang.error instanceof ApiError ? setLang.error.code : undefined;

  return (
    <Page q={home} hasData={Boolean(home.data)}>
      <Section title="more.language" />
      <Card>
        <Chips
          options={LANGS.map((l) => ({ value: l, label: LANG_NAMES[l] }))}
          value={setLang.isPending ? (setLang.variables ?? currentLang()) : currentLang()}
          onChange={(l) => l !== currentLang() && setLang.mutate(l)}
        />
        <Text style={{ color: theme.sub, fontSize: 13 }}>{t("more.languageHint")}</Text>
        {setLang.isError ? (
          <Text style={[s.error, { color: theme.red }]}>{t(errorKey(code))}</Text>
        ) : null}
      </Card>

      <Section title="more.appearance" />
      <Card>
        <ThemePicker />
      </Card>

      <Section title="requests.title" />
      <Card>
        <ListRow
          icon="chatbox-ellipses-outline"
          title={t("more.requests")}
          onPress={() => router.push("/(parent)/requests")}
        />
      </Card>

      <Section title="more.account" />
      <Button
        kind="danger"
        icon="log-out-outline"
        label="pin.signOut"
        busy={leaving}
        onPress={signOut}
      />
    </Page>
  );
}
