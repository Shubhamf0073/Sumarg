import { getLocales } from "expo-localization";
import * as SecureStore from "expo-secure-store";
import { useCallback, useEffect, useState } from "react";
import { type Lang, pickLang } from "../i18n";

const KEY = "sumarg.langAsked";

/**
 * The language to offer once on this install (human decision 2026-12-17): the phone is in Gujarati or Hindi and the
 * saved language (the school's import, default English) differs. A phone in English never overrides a saved gu/hi.
 */
export function langSuggestion(
  saved: Lang,
  device: string | null | undefined,
  asked: boolean,
): Lang | null {
  if (asked) return null;
  const phone = pickLang(device);
  return phone !== "en" && phone !== saved ? phone : null;
}

/** The offer for this install (null = none or answered) and `done()` to stop offering it. */
export function useLangSuggestion(saved: Lang | undefined) {
  const [asked, setAsked] = useState<boolean | null>(null);
  useEffect(() => {
    SecureStore.getItemAsync(KEY)
      .then((v) => setAsked(v === "1"))
      .catch(() => setAsked(true)); // store unavailable: don't nag on every start
  }, []);
  const done = useCallback(() => {
    setAsked(true);
    void SecureStore.setItemAsync(KEY, "1").catch(() => undefined);
  }, []);
  const offer =
    saved && asked === false ? langSuggestion(saved, getLocales()[0]?.languageCode, false) : null;
  return { offer, done };
}
