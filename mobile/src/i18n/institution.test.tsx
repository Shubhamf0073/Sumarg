import { afterEach, beforeEach, describe, expect, it, jest } from "@jest/globals";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react-native";
import type { ReactNode } from "react";
import Login from "../../app/(auth)/login";
import DriverHome from "../../app/(driver)/driver-home";
import ParentLayout from "../../app/(parent)/_layout";
import ParentHome from "../../app/(parent)/parent-home";
import StaffMore from "../../app/(staff)/staff-more";
import { api } from "../api/client";
import { FEATURES_OFF, type InstitutionKind, meKey, resetFeatures } from "../features";
import { initLang, instKey, isCampusKind, type Lang, tk } from "./index";

const mockTabOptions: Record<string, { title?: string }> = {};
jest.mock("expo-router", () => {
  const Tabs = ({ children }: { children: ReactNode }) => children;
  Tabs.Screen = ({ name, options }: { name: string; options: { title?: string } }) => {
    mockTabOptions[name] = options;
    return null;
  };
  return {
    Tabs,
    router: {
      push: jest.fn(),
      navigate: jest.fn(),
      back: jest.fn(),
      replace: jest.fn(),
      canGoBack: jest.fn(() => false),
      setParams: jest.fn(),
    },
    useRouter: () => ({
      push: jest.fn(),
      replace: jest.fn(),
      back: jest.fn(),
    }),
    useLocalSearchParams: () => ({}),
  };
});
jest.mock("expo-location", () => ({}));
jest.mock("expo-task-manager", () => ({ defineTask: jest.fn() }));
jest.mock("../api/auth", () => ({
  MOBILE_RE: /^[6-9]\d{9}$/,
  SCHOOL_CODE_RE: /^[a-z0-9-]+$/,
  normalise: (v: { school_code: string; mobile: string }) => ({
    school_code: v.school_code.trim().toLowerCase(),
    mobile: v.mobile.trim(),
  }),
  SignInError: class SignInError extends Error {
    key = "auth.err.network" as const;
  },
  registerPushToken: jest.fn(),
  useAuthConfig: () => ({ data: { staging_disable_2fa: false }, isLoading: false }),
  useRequestCode: () => ({ mutate: jest.fn(), isPending: false, error: null, reset: jest.fn() }),
  useRequestStudentCode: () => ({
    mutate: jest.fn(),
    isPending: false,
    error: null,
    reset: jest.fn(),
  }),
}));
jest.mock("../session/signOut", () => ({
  useSignOut: () => ({ signOut: jest.fn(), leaving: false }),
}));
jest.mock("../api/client", () => ({
  api: { GET: jest.fn(), POST: jest.fn() },
  BASE_URL: "http://test",
}));

const get = api.GET as unknown as ReturnType<typeof jest.fn<(path: string) => Promise<unknown>>>;
const ok = (data: unknown) => Promise.resolve({ data, response: { ok: true, status: 200 } });

const parentHomeData = {
  today: "2026-12-27",
  language: "en",
  children: [
    {
      id: 10,
      name: "Riya Shah",
      class_name: "CSE-4",
      section: "A",
      trips: [
        {
          direction: "to_school",
          route: { id: 1, code: "C1", name: "North Campus" },
          stop: { id: 2, name: "Hostel Gate", planned_offset_s: 600 },
          planned_start: "07:30",
          trip_id: 99,
          status: "started",
          absent: false,
          boarded_at: null,
          alighted_at: null,
        },
        {
          direction: "from_school",
          route: { id: 2, code: "C2", name: "Return Campus" },
          stop: { id: 2, name: "Hostel Gate", planned_offset_s: 600 },
          planned_start: "17:00",
          trip_id: 100,
          status: "scheduled",
          absent: false,
          boarded_at: null,
          alighted_at: null,
        },
      ],
    },
  ],
  announcements: [],
};

const crewTodayData = {
  trips: [
    {
      id: 42,
      route: { id: 1, code: "C1", name: "North Campus", direction: "to_school" },
      bus: "GJ-18-AB-4321",
      planned_start: "07:30",
      status: "started",
      role: "driver",
      inspection_ok: true,
      inspection_overridden: false,
      cancel_reason: null,
      stops: [],
      off_stop: [],
    },
  ],
};

function serve(kind: InstitutionKind | "error", language: "en" | "gu" | "hi" = "en") {
  get.mockImplementation((path: string) => {
    if (path === "/api/me") {
      if (kind === "error") {
        return Promise.resolve({ error: {}, response: { ok: false, status: 500 } });
      }
      return ok({
        client: "parent_app",
        school: { id: 1, code: "iit-gn", name: "IIT Gandhinagar", institution_kind: kind },
        features: FEATURES_OFF,
      });
    }
    if (path === "/api/parent/home") return ok({ ...parentHomeData, language });
    if (path === "/api/crew/today") return ok(crewTodayData);
    return Promise.resolve({ error: {}, response: { ok: false, status: 404 } });
  });
}

let qc: QueryClient;
function show(ui: ReactNode) {
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>);
}

async function meSettled() {
  await waitFor(() => {
    const st = qc.getQueryState(meKey);
    expect(Boolean(st && st.status !== "pending")).toBe(true);
  });
}

beforeEach(() => {
  qc = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
  get.mockReset();
  resetFeatures();
  initLang("en");
  for (const k of Object.keys(mockTabOptions)) delete mockTabOptions[k];
});

afterEach(() => {
  qc.clear();
  initLang("en");
  jest.restoreAllMocks();
});

describe("institution_kind helper", () => {
  it("recognizes university and trust as campus kinds and defaults others to school", () => {
    expect(isCampusKind("school")).toBe(false);
    expect(isCampusKind(undefined)).toBe(false);
    expect(isCampusKind(null)).toBe(false);
    expect(isCampusKind("university")).toBe(true);
    expect(isCampusKind("trust")).toBe(true);

    expect(instKey("dir.to_school", "school")).toBe("dir.to_school");
    expect(instKey("dir.to_school", "university")).toBe("dir.to_campus");
    expect(instKey("dir.from_school", "trust")).toBe("dir.from_campus");
    expect(instKey("inst.office", "university")).toBe("inst.officeCampus");
    expect(instKey("tab.children", "university")).toBe("tab.students");
    expect(instKey("inst.classLabel", "trust")).toBe("inst.deptSemLabel");
  });

  it("translates adaptive 6-token vocabulary across en, gu, and hi", () => {
    initLang("en");
    expect(tk("dir.to_school", "school")).toBe("To school");
    expect(tk("dir.to_school", "university")).toBe("To campus");
    expect(tk("dir.from_school", "trust")).toBe("From campus");
    expect(tk("inst.office", "school")).toBe("School Office");
    expect(tk("inst.office", "university")).toBe("Transport Office");
    expect(tk("tab.children", "university")).toBe("My Students");
    expect(tk("inst.classLabel", "trust")).toBe("Dept / Sem");

    initLang("gu");
    expect(tk("dir.to_school", "university")).toBe("કેમ્પસ તરફ");
    expect(tk("dir.from_school", "university")).toBe("કેમ્પસથી પરત");
    expect(tk("inst.office", "trust")).toBe("ટ્રાન્સપોર્ટ ઓફિસ");
    expect(tk("tab.children", "university")).toBe("મારા વિદ્યાર્થીઓ");
    expect(tk("inst.classLabel", "university")).toBe("વિભાગ / સેમ");

    initLang("hi");
    expect(tk("dir.to_school", "university")).toBe("कैंपस की ओर");
    expect(tk("dir.from_school", "trust")).toBe("कैंपस से वापसी");
    expect(tk("inst.office", "university")).toBe("ट्रांसपोर्ट ऑफिस");
    expect(tk("tab.children", "trust")).toBe("मेरे विद्यार्थी");
    expect(tk("inst.classLabel", "university")).toBe("विभाग / सेम");
  });
});

describe("pre-login institution-inclusive copy", () => {
  it.each<[Lang, string, RegExp]>([
    ["en", "Campus / institution code", /Campus transport & safety/],
    ["gu", "કેમ્પસ / સંસ્થા કોડ", /કેમ્પસ ટ્રાન્સપોર્ટ અને સુરક્ષા/],
    ["hi", "कैंपस / संस्था कोड", /कैंपस ट्रांसपोर्ट और सुरक्षा/],
  ])("renders %s institution-inclusive login label and subtitle", async (lang, label, subRe) => {
    initLang(lang);
    await show(<Login />);
    expect(screen.getByText(label)).toBeTruthy();
    expect(screen.getByLabelText(label)).toBeTruthy();
    expect(screen.getByText(subRe)).toBeTruthy();
  });
});

describe("post-login screens adapt to institution_kind", () => {
  it("renders school vocabulary for school and /api/me error fallback", async () => {
    serve("school");
    await show(<ParentHome />);
    expect(await screen.findByText("To school")).toBeTruthy();
    expect(screen.getByText("From school")).toBeTruthy();
    expect(screen.getByText("Class: CSE-4 A")).toBeTruthy();

    qc.clear();
    serve("error");
    await show(<ParentLayout />);
    await meSettled();
    expect(mockTabOptions.children?.title).toBe("My Children");
  });

  it("renders university vocabulary on ParentHome, ParentLayout, DriverHome, and StaffMore", async () => {
    serve("university");
    await show(
      <>
        <ParentLayout />
        <ParentHome />
        <DriverHome />
        <StaffMore />
      </>,
    );
    await meSettled();
    expect((await screen.findAllByText("To campus")).length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText("From campus")).toBeTruthy();
    expect(screen.getByText("Dept / Sem: CSE-4 A")).toBeTruthy();
    expect(screen.getByText("Transport Office")).toBeTruthy();
    expect(mockTabOptions.children?.title).toBe("My Students");
  });

  it("renders trust vocabulary in Gujarati", async () => {
    serve("trust", "gu");
    await show(<ParentHome />);
    expect(await screen.findByText("કેમ્પસ તરફ")).toBeTruthy();
    expect(screen.getByText("કેમ્પસથી પરત")).toBeTruthy();
    expect(screen.getByText("વિભાગ / સેમ: CSE-4 A")).toBeTruthy();
  });
});
