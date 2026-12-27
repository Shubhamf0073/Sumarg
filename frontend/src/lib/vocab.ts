import { useMe } from "../api/auth";
import type { components } from "../api/schema";

export type InstitutionKind = components["schemas"]["SchoolBody"]["institution_kind"];
export type BoardKind = NonNullable<components["schemas"]["SchoolIn"]["board"]>;

export interface Vocab {
  kind: InstitutionKind;
  dest: string;
  destLower: string;
  toDest: string;
  fromDest: string;
  office: string;
  groupLabel: string;
  classCol: string;
  idLabel: string;
}

const VOCAB: Record<InstitutionKind, Vocab> = {
  school: {
    kind: "school",
    dest: "School",
    destLower: "school",
    toDest: "To school",
    fromDest: "From school",
    office: "School Office",
    groupLabel: "Class & section",
    classCol: "Class",
    idLabel: "Admission no.",
  },
  university: {
    kind: "university",
    dest: "Campus",
    destLower: "campus",
    toDest: "To campus",
    fromDest: "From campus",
    office: "Transport Office",
    groupLabel: "Dept / semester",
    classCol: "Dept / Sem",
    idLabel: "Enrollment no.",
  },
  trust: {
    kind: "trust",
    dest: "Campus",
    destLower: "campus",
    toDest: "To campus",
    fromDest: "From campus",
    office: "Transport Office",
    groupLabel: "Class / dept",
    classCol: "Class / Dept",
    idLabel: "Enrollment / ID no.",
  },
};

export const INSTITUTION_KIND_OPTIONS: { value: InstitutionKind; label: string; short: string }[] =
  [
    { value: "school", label: "School (K-12)", short: "School" },
    { value: "university", label: "University / College", short: "University" },
    { value: "trust", label: "Multi-campus Trust", short: "Trust" },
  ];

export const BOARD_OPTIONS: { value: BoardKind; label: string }[] = [
  { value: "CBSE", label: "CBSE" },
  { value: "ICSE", label: "ICSE" },
  { value: "GSEB", label: "GSEB" },
  { value: "IB", label: "IB" },
  { value: "IGCSE", label: "IGCSE" },
  { value: "UGC", label: "UGC" },
  { value: "AICTE", label: "AICTE" },
  { value: "state_university", label: "State university" },
  { value: "autonomous", label: "Autonomous" },
  { value: "other", label: "Other" },
];

export function institutionKindLabel(kind?: InstitutionKind | null): string {
  return INSTITUTION_KIND_OPTIONS.find((o) => o.value === kind)?.label ?? "School (K-12)";
}

export function institutionKindShort(kind?: InstitutionKind | null): string {
  return INSTITUTION_KIND_OPTIONS.find((o) => o.value === kind)?.short ?? "School";
}

export function boardLabel(board?: string | null): string {
  if (!board) return "affiliation not set";
  return BOARD_OPTIONS.find((o) => o.value === board)?.label ?? board;
}

/** Adaptive portal vocabulary for the institution kind (ADR A40, docs/09 V40). Defaults to K-12 school. */
export function vocabFor(kind?: InstitutionKind): Vocab {
  return VOCAB[kind ?? "school"];
}

/** The signed-in institution's adaptive vocabulary. Defaults to school until `/api/me` resolves. */
export function useVocab(): Vocab {
  return vocabFor(useMe().data?.school.institution_kind);
}
