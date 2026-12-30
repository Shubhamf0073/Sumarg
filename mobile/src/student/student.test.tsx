import { afterEach, beforeEach, describe, expect, it, jest } from "@jest/globals";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react-native";
import type { ReactNode } from "react";
import * as RN from "react-native";
import { ScrollView, StyleSheet } from "react-native";
import ParentHome from "../../app/(parent)/parent-home";
import StudentHomeScreen from "../../app/(student)/student-home";
import StudentNoticesScreen from "../../app/(student)/student-notices";
import StudentPassScreen from "../../app/(student)/student-pass";
import StudentTrackingScreen from "../../app/(student)/student-tracking";
import { requestStudentCode, SignInError, verifyStudentCode } from "../api/auth";
import { api } from "../api/client";
import { FEATURES_OFF, resetFeatures } from "../features";
import { initLang } from "../i18n";
import { saveSession } from "../session/store";
import { computeClockOffsetMs, istLiveStamp, pickHeroTrip } from "./format";

jest.mock("expo-notifications", () => ({}));
jest.mock("expo-secure-store", () => ({
  getItemAsync: jest.fn(() => Promise.resolve(null)),
  setItemAsync: jest.fn(() => Promise.resolve()),
  deleteItemAsync: jest.fn(() => Promise.resolve()),
}));
const mockStudentRedirects: string[] = [];
jest.mock("expo-router", () => ({
  Redirect: ({ href }: { href: string }) => {
    mockStudentRedirects.push(href);
    return null;
  },
  router: { push: jest.fn(), replace: jest.fn(), back: jest.fn() },
  useLocalSearchParams: () => ({}),
}));
jest.mock("../session/install", () => ({ installId: jest.fn(() => Promise.resolve("inst-1")) }));
jest.mock("../session/store", () => ({
  saveSession: jest.fn(() => Promise.resolve()),
  clearSession: jest.fn(() => Promise.resolve()),
  setMustChangePin: jest.fn(() => Promise.resolve()),
  currentToken: () => "t1.tok",
}));
jest.mock("../session/signOut", () => ({
  useSignOut: () => ({ signOut: jest.fn(), leaving: false }),
}));
jest.mock("../parent/useScreenActive", () => ({ useScreenActive: () => true }));
jest.mock("../api/client", () => ({
  api: { GET: jest.fn(), POST: jest.fn(), DELETE: jest.fn() },
  BASE_URL: "http://test",
}));

const mockGet = api.GET as unknown as ReturnType<
  typeof jest.fn<(path: string, opts?: unknown) => Promise<unknown>>
>;
const mockPost = api.POST as unknown as ReturnType<
  typeof jest.fn<(path: string, opts?: unknown) => Promise<unknown>>
>;
const mockDelete = api.DELETE as unknown as ReturnType<
  typeof jest.fn<(path: string, opts?: unknown) => Promise<unknown>>
>;

const ok = (data: unknown, status = 200) => Promise.resolve({ data, response: { ok: true, status } });

const studentHomeBase = {
  today: "2026-12-27",
  language: "en" as const,
  self_absence_enabled: false,
  unread_notifications: 3,
  student: {
    id: 101,
    name: "Kabir Mehta",
    first_name: "Kabir",
    admission_no: "2026-CS-042",
    class_name: "B.Tech CSE",
    section: "Sem 4",
    campus_id: 1,
    campus_name: "Main Campus",
    card_last4: "9A2F",
    transport: true,
    server_time: "2026-12-27T02:15:10Z", // 07:45:10 IST
  },
  trips: [
    {
      direction: "to_school" as const,
      route: { id: 1, code: "R-12", name: "Navrangpura Express" },
      stop: { id: 9, planned_offset_s: 600 },
      trip_id: 55,
      status: "started" as const,
      stage: "boarded" as const,
      planned_start: "07:30",
      started_at: "2026-12-27T02:00:00Z",
      ended_at: null,
      boarded_at: "2026-12-27T02:12:00Z",
      alighted_at: null,
      absent: false,
      bus_label: "Bus 12",
      bus_reg_no: "GJ-01-XX-1234",
      driver_name: "Ramesh Bhai",
    },
    {
      direction: "from_school" as const,
      route: { id: 2, code: "R-12B", name: "Evening Return" },
      stop: { id: 9, planned_offset_s: 900 },
      trip_id: null,
      status: "scheduled" as const,
      stage: "scheduled" as const,
      planned_start: "17:00",
      started_at: null,
      ended_at: null,
      boarded_at: null,
      alighted_at: null,
      absent: false,
      bus_label: "Bus 12",
      bus_reg_no: "GJ-01-XX-1234",
      driver_name: null,
    },
  ],
  announcements: [
    {
      id: 77,
      title: "Gate 2 pickup",
      body: "Use Gate 2 after 5 PM today.",
      created_at: "2026-12-27T01:00:00Z",
    },
  ],
};

let qc: QueryClient;
function show(ui: ReactNode) {
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>);
}

beforeEach(() => {
  qc = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
  mockGet.mockReset();
  mockPost.mockReset();
  mockDelete.mockReset();
  (saveSession as jest.Mock).mockClear();
  resetFeatures();
  initLang("en");
});

afterEach(() => {
  qc.clear();
  initLang("en");
  jest.useRealTimers();
  jest.restoreAllMocks();
});

describe("student format helpers", () => {
  it("formats IST live timestamps and computes clock offset", () => {
    const serverIso = "2026-12-27T02:15:10Z";
    const offset = computeClockOffsetMs(serverIso, Date.parse("2026-12-27T02:15:00Z"));
    expect(offset).toBe(10_000);
    expect(istLiveStamp(Date.parse(serverIso))).toBe("07:45:10 IST · 27 Dec 2026");
  });

  it("prioritizes boarded over in_transit and scheduled for hero card", () => {
    const hero = pickHeroTrip(studentHomeBase.trips);
    expect(hero?.stage).toBe("boarded");
    expect(hero?.direction).toBe("to_school");
  });
});

describe("student OTP auth contract", () => {
  it("accepts HTTP 200 on /api/student/auth/otp/send and rejects parent-style 202", async () => {
    mockPost.mockResolvedValueOnce({ data: "", response: { status: 200, ok: true } });
    await expect(
      requestStudentCode({ school_code: "iit-gn", mobile: "9876543210" }),
    ).resolves.toEqual({ stagingDirect: false });
    expect(mockPost).toHaveBeenCalledWith("/api/student/auth/otp/send", {
      body: { school_code: "iit-gn", mobile: "9876543210", install_id: "inst-1" },
      parseAs: "text",
    });

    mockPost.mockResolvedValueOnce({ response: { status: 202, ok: true } });
    await expect(
      requestStudentCode({ school_code: "iit-gn", mobile: "9876543210" }),
    ).rejects.toBeInstanceOf(SignInError);
  });

  it("saves session with principal student on /api/student/auth/otp/verify", async () => {
    mockPost.mockResolvedValueOnce({
      data: { token: "t1.student-tok" },
      response: { status: 200, ok: true },
    });
    await verifyStudentCode({ school_code: "iit-gn", mobile: "9876543210", code: "123456" });
    expect(mockPost).toHaveBeenCalledWith("/api/student/auth/otp/verify", {
      body: {
        school_code: "iit-gn",
        mobile: "9876543210",
        code: "123456",
        install_id: "inst-1",
      },
    });
    expect(saveSession).toHaveBeenCalledWith({ token: "t1.student-tok", principal: "student" });
  });
});

describe("StudentHomeScreen", () => {
  it("renders hero ride card, 3-stat strip, stepper, and hides self-absence when disabled", async () => {
    mockGet.mockImplementation((path: string) => {
      if (path === "/api/me") {
        return ok({
          client: "student_app",
          school: { id: 1, code: "iit-gn", name: "IITGN", institution_kind: "university" },
          features: FEATURES_OFF,
        });
      }
      if (path === "/api/student/home") return ok(studentHomeBase);
      return Promise.resolve({ response: { ok: false, status: 404 } });
    });

    await show(<StudentHomeScreen />);
    expect(await screen.findByText("Kabir Mehta")).toBeTruthy();
    expect(screen.getAllByText("Boarded").length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText("Bus 12 · GJ-01-XX-1234")).toBeTruthy();
    expect(screen.getByText("Driver: Ramesh Bhai")).toBeTruthy();
    expect(screen.getByText("••••9A2F")).toBeTruthy();
    expect(screen.getByText("3")).toBeTruthy();
    expect(screen.getAllByText("Pickup scheduled").length).toBe(2);
    expect(screen.queryByText("Mark absent today")).toBeNull();
    expect(mockGet.mock.calls.some(([p]) => p === "/api/student/absences")).toBe(false);
  });

  it("shows self-absence controls and cancels only student-marked absences when enabled", async () => {
    mockGet.mockImplementation((path: string) => {
      if (path === "/api/me") {
        return ok({
          client: "student_app",
          school: { id: 1, code: "iit-gn", name: "IITGN", institution_kind: "university" },
          features: FEATURES_OFF,
        });
      }
      if (path === "/api/student/home") {
        return ok({ ...studentHomeBase, self_absence_enabled: true });
      }
      if (path === "/api/student/absences") {
        return ok({
          items: [
            {
              id: 11,
              on_date: "2026-12-28",
              direction: "to_school",
              reason: "Lab exam",
              by_student: true,
              created_at: "2026-12-27T02:00:00Z",
            },
            {
              id: 12,
              on_date: "2026-12-29",
              direction: "both",
              reason: "Family trip",
              by_student: false,
              created_at: "2026-12-27T02:00:00Z",
            },
          ],
        });
      }
      return Promise.resolve({ response: { ok: false, status: 404 } });
    });
    mockDelete.mockResolvedValueOnce({ response: { ok: true, status: 204 } });

    await show(<StudentHomeScreen />);
    expect(await screen.findByText("Mark absent")).toBeTruthy();
    expect(
      screen.getByText("Linked parents / guardians are notified automatically."),
    ).toBeTruthy();
    expect(
      screen.getByText(
        "For today: the morning trip until 6:00 AM, the afternoon trip until 12:00 noon.",
      ),
    ).toBeTruthy();
    expect(screen.getByText("12-28")).toBeTruthy();
    expect(await screen.findByText("By you")).toBeTruthy();
    expect(screen.getByText("By parent")).toBeTruthy();

    const cancelButtons = screen.getAllByRole("button", { name: "Cancel" });
    expect(cancelButtons).toHaveLength(1);
    const cancelBtn = cancelButtons[0];
    if (!cancelBtn) throw new Error("Cancel button missing");
    await fireEvent.press(cancelBtn);
    await waitFor(() =>
      expect(mockDelete).toHaveBeenCalledWith("/api/student/absences/{id}", {
        params: { path: { id: 11 } },
      }),
    );
  });
});

describe("StudentPassScreen", () => {
  it("renders live-ticking IST Digital Campus Bus Pass in Dark mode", async () => {
    jest.useFakeTimers();
    jest.setSystemTime(new Date("2026-12-27T02:15:10Z"));
    jest.spyOn(RN, "useColorScheme").mockReturnValue("dark");
    mockGet.mockImplementation((path: string) => {
      if (path === "/api/me") {
        return ok({
          client: "student_app",
          school: { id: 1, code: "iit-gn", name: "IITGN", institution_kind: "university" },
          features: FEATURES_OFF,
        });
      }
      if (path === "/api/student/home") return ok(studentHomeBase);
      return Promise.resolve({ response: { ok: false, status: 404 } });
    });

    const view = await show(<StudentPassScreen />);
    expect(await screen.findByText("Kabir Mehta")).toBeTruthy();
    expect(screen.getByText("Enrollment no.")).toBeTruthy();
    expect(screen.getByText("2026-CS-042")).toBeTruthy();
    expect(screen.getByText("•••• 9A2F")).toBeTruthy();
    expect(screen.getByText("Active pass")).toBeTruthy();
    expect(screen.getByText("Live pass · screenshots not valid")).toBeTruthy();
    expect(screen.getByTestId("live-ist-clock").props.children).toBe("07:45:10 IST · 27 Dec 2026");

    const scroll = screen.getByTestId("page-scroll");
    expect(StyleSheet.flatten(scroll.props.style).backgroundColor).toBe("#121726");

    await act(async () => {
      jest.advanceTimersByTime(1000);
    });
    expect(screen.getByTestId("live-ist-clock").props.children).toBe("07:45:11 IST · 27 Dec 2026");
    await view.unmount();
    jest.clearAllTimers();
  });
});

describe("StudentNoticesScreen", () => {
  it("renders announcements, mark read, notifications, and account controls", async () => {
    mockGet.mockImplementation((path: string) => {
      if (path === "/api/student/home") return ok(studentHomeBase);
      if (path === "/api/student/notifications") {
        return ok({
          items: [
            {
              id: 301,
              event: "boarded",
              title: "Boarded Bus 12",
              body: "You boarded at 07:42 IST.",
              at: "2026-12-27T02:12:00Z",
              data: {},
            },
          ],
          next: null,
        });
      }
      return Promise.resolve({ response: { ok: false, status: 404 } });
    });
    mockPost.mockResolvedValueOnce({ response: { ok: true, status: 204 } });

    await show(<StudentNoticesScreen />);
    expect(await screen.findByText("Gate 2 pickup")).toBeTruthy();
    expect(await screen.findByText("Boarded Bus 12")).toBeTruthy();
    expect(screen.getByText("Sign out")).toBeTruthy();

    await fireEvent.press(screen.getByRole("button", { name: "Mark as read" }));
    await waitFor(() =>
      expect(mockPost).toHaveBeenCalledWith("/api/student/announcements/{id}/read", {
        params: { path: { id: 77 } },
      }),
    );
  });
});

describe("ParentHome enriched ride card", () => {
  it("renders 3-stat strip, stage pill, bus/driver info, and journey stepper", async () => {
    mockGet.mockImplementation((path: string) => {
      if (path === "/api/me") {
        return ok({
          client: "parent_app",
          school: { id: 1, code: "dps", name: "DPS", institution_kind: "school" },
          features: FEATURES_OFF,
        });
      }
      if (path === "/api/parent/home") {
        return ok({
          today: "2026-12-27",
          language: "en",
          unread_notifications: 4,
          children: [
            {
              id: 10,
              name: "Aarav Patel",
              class_name: "4",
              section: "A",
              trips: [
                {
                  direction: "to_school",
                  route: { id: 1, code: "R-04", name: "Bopal Loop" },
                  stop: { id: 2, name: "Park Gate", planned_offset_s: 600 },
                  planned_start: "07:00",
                  trip_id: 99,
                  status: "started",
                  stage: "in_transit",
                  started_at: "2026-12-27T01:30:00Z",
                  ended_at: null,
                  absent: false,
                  boarded_at: null,
                  alighted_at: null,
                  bus_label: "Bus 04",
                  bus_reg_no: "GJ-01-ZZ-0004",
                  driver_name: "Mahesh Patel",
                },
              ],
            },
          ],
          announcements: [],
        });
      }
      return Promise.resolve({ response: { ok: false, status: 404 } });
    });

    await show(<ParentHome />);
    expect(await screen.findByText("Aarav Patel")).toBeTruthy();
    expect(screen.getByText("4")).toBeTruthy();
    expect(screen.getByText("Bus on the way")).toBeTruthy();
    expect(screen.getByText("Bus 04 · GJ-01-ZZ-0004")).toBeTruthy();
    expect(screen.getByText("Driver: Mahesh Patel")).toBeTruthy();
    expect(screen.getByText("Pickup scheduled")).toBeTruthy();
    expect(screen.getByText("Arrived / Dropped")).toBeTruthy();
    expect(screen.queryByText(/Park Gate/)).toBeNull();
  });
});

describe("Session store student principal persistence", () => {
  it("restores a saved student session from SecureStore on cold loadSession()", async () => {
    const SecureStore = jest.requireMock("expo-secure-store") as {
      getItemAsync: ReturnType<typeof jest.fn<() => Promise<string | null>>>;
    };
    const actualStore = jest.requireActual("../session/store") as typeof import("../session/store");
    SecureStore.getItemAsync.mockResolvedValueOnce(
      JSON.stringify({ token: "42.student-tok", principal: "student" }),
    );
    await actualStore.loadSession();
    expect(actualStore.currentPrincipal()).toBe("student");
    expect(actualStore.currentToken()).toBe("42.student-tok");
    await actualStore.clearSession();
  });
});

describe("Student OpenStreetMap live tracking", () => {
  afterEach(() => {
    mockStudentRedirects.length = 0;
    resetFeatures();
  });

  it("redirects student-tracking to student-home when live_location is off", async () => {
    resetFeatures();
    await show(<StudentTrackingScreen />);
    expect(mockStudentRedirects).toEqual(["/(student)/student-home"]);
  });

  it("renders OpenStreetMap tiles, route stops, and live bus pin when live_location is on", async () => {
    mockGet.mockImplementation((path: string) => {
      if (path === "/api/me") {
        return ok({
          client: "student_app",
          school: { id: 2, code: "demo-uni", name: "Sabarmati Tech", institution_kind: "university" },
          features: { sos: false, live_location: true, boarding_photos: false },
        });
      }
      if (path === "/api/student/home") {
        return ok(studentHomeBase);
      }
      if (path === "/api/student/live/{route_id}") {
        return ok({
          trip_id: 55,
          route: { id: 1, code: "R-12", name: "Navrangpura Express", polyline: null },
          bus: { id: 12, reg_no: "GJ-01-XX-1234", label: "Bus 12" },
          online: true,
          position: {
            lat: 23.1605,
            lon: 72.658,
            speed_kmh: 32,
            heading: 65,
            at: new Date().toISOString(),
          },
          next_stop: { id: 9, name: "Infocity Gate", eta_at: new Date(Date.now() + 240_000).toISOString() },
          stops: [
            { id: 8, ord: 1, name: "Kudasan", lat: 23.17, lon: 72.64 },
            { id: 9, ord: 2, name: "Infocity Gate", lat: 23.16, lon: 72.66 },
          ],
        });
      }
      if (path === "/api/student/trips/{id}") {
        return ok({
          id: 55,
          direction: "to_school",
          status: "started",
          route: { id: 1, code: "R-12", name: "Navrangpura Express" },
          bus_label: "Bus 12",
          bus_reg_no: "GJ-01-XX-1234",
          started_at: "2026-12-27T02:00:00Z",
          ended_at: null,
          stops: [],
          boardings: [],
        });
      }
      return Promise.resolve({ response: { ok: false, status: 404 } });
    });

    // Prime /api/me feature flag first via StudentHomeScreen (shows Track the bus CTA too).
    await show(<StudentHomeScreen />);
    expect(await screen.findByText("Track the bus")).toBeTruthy();

    await show(<StudentTrackingScreen />);
    expect(await screen.findByText("© OpenStreetMap contributors")).toBeTruthy();
    expect(screen.getAllByText(/Infocity Gate/).length).toBeGreaterThan(0);
  });
});
