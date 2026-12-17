import { useQueryClient } from "@tanstack/react-query";
import { router } from "expo-router";
import { useState } from "react";
import { Text } from "react-native";
import { api } from "../../src/api/client";
import { ApiError, useHome, useSetLanguage } from "../../src/api/parent";
import { currentLang, LANG_NAMES, LANGS, t, useLang } from "../../src/i18n";
import { errorKey } from "../../src/parent/format";
import { clearSession } from "../../src/session/store";
import { Button, Card, Chips, Page, Section, s } from "../../src/ui/kit";

/** More: language (app + push, Phase 1's only setting), requests, sign out. */
export default function ParentMore() {
  useLang();
  const home = useHome();
  const setLang = useSetLanguage();
  const qc = useQueryClient();
  const [leaving, setLeaving] = useState(false);
  const code = setLang.error instanceof ApiError ? setLang.error.code : undefined;

  const signOut = async () => {
    setLeaving(true);
    try {
      await api.POST("/api/auth/logout");
    } catch {
      // offline: the session is dropped here anyway and expires on the server
    }
    qc.clear();
    await clearSession();
  };

  return (
    <Page q={home} hasData={Boolean(home.data)}>
      <Section title="more.language" />
      <Card>
        <Chips
          options={LANGS.map((l) => ({ value: l, label: LANG_NAMES[l] }))}
          value={setLang.isPending ? (setLang.variables ?? currentLang()) : currentLang()}
          onChange={(l) => l !== currentLang() && setLang.mutate(l)}
        />
        <Text style={{ color: "#475569" }}>{t("more.languageHint")}</Text>
        {setLang.isError ? <Text style={s.error}>{t(errorKey(code))}</Text> : null}
      </Card>

      <Section title="requests.title" />
      <Button kind="soft" label="more.requests" onPress={() => router.push("/(parent)/requests")} />

      <Section title="more.account" />
      <Button kind="danger" label="pin.signOut" busy={leaving} onPress={() => void signOut()} />
    </Page>
  );
}
