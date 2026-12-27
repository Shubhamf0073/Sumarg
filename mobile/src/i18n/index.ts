import { getLocales } from "expo-localization";
import { useSyncExternalStore } from "react";
import type { InstitutionKind } from "../features";
import en from "./en.json";
import gu from "./gu.json";
import hi from "./hi.json";

export type StringKey = keyof typeof en;
export type Lang = "en" | "gu" | "hi";

export const LANGS: readonly Lang[] = ["en", "gu", "hi"];

/** Language names in their own script, whatever the app's language. */
export const LANG_NAMES: Record<Lang, string> = { en: "English", gu: "ગુજરાતી", hi: "हिन्दी" };

const TABLES: Record<Lang, Record<string, string>> = { en, gu, hi };

export function pickLang(code: string | null | undefined): Lang {
  return code === "gu" || code === "hi" ? code : "en";
}

let lang: Lang = "en";
const listeners = new Set<() => void>();

/** Device language by default; the parent's saved language (from `/parent/home`) once it is known. */
export function initLang(override?: Lang): void {
  const next = override ?? pickLang(getLocales()[0]?.languageCode);
  if (next === lang) return;
  lang = next;
  for (const l of listeners) l();
}

export function currentLang(): Lang {
  return lang;
}

/** Re-renders on a language change; the root layout keys the screens by it so every `t()` is read again. */
export function useLang(): Lang {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => {
        listeners.delete(l);
      };
    },
    () => lang,
  );
}

export function t(key: StringKey): string {
  return TABLES[lang][key] ?? en[key];
}

/** `t()` with `{name}` placeholders filled in. */
export function tf(key: StringKey, vars: Record<string, string | number>): string {
  return t(key).replace(/\{(\w+)\}/g, (m, k: string) => (k in vars ? String(vars[k]) : m));
}

const CAMPUS_KEYS: Partial<Record<StringKey, StringKey>> = {
  "dir.to_school": "dir.to_campus",
  "dir.from_school": "dir.from_campus",
  "inst.office": "inst.officeCampus",
  "tab.children": "tab.students",
  "inst.classLabel": "inst.deptSemLabel",
  "child.title": "student.title",
  "requests.child": "requests.student",
  "home.noChildren": "home.noStudents",
  "requests.send": "requests.sendCampus",
  "staff.portalHint": "staff.portalHintCampus",
  "live.noneRunning": "live.noneRunningCampus",
  "pass.admissionNo": "pass.enrollmentNo",
};

/** Whether `institution_kind` uses campus/student vocabulary instead of K-12 school/child vocabulary. */
export function isCampusKind(kind: InstitutionKind | null | undefined): boolean {
  return kind === "university" || kind === "trust";
}

/** Resolves an adaptive `StringKey` for `school` vs `university`/`trust` (for `Button`/`Empty`/`Section` props). */
export function instKey(key: StringKey, kind: InstitutionKind | null | undefined): StringKey {
  return isCampusKind(kind) ? (CAMPUS_KEYS[key] ?? key) : key;
}

/** Translates an adaptive key according to `institution_kind` (`school` default). */
export function tk(key: StringKey, kind: InstitutionKind | null | undefined): string {
  return t(instKey(key, kind));
}
