import { afterEach, beforeEach, describe, expect, it, jest } from "@jest/globals";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react-native";
import { router } from "expo-router";
import type { ReactNode } from "react";
import * as RN from "react-native";
import { ScrollView, StyleSheet } from "react-native";
import DriverHome from "../../app/(driver)/driver-home";
import ParentLayout from "../../app/(parent)/_layout";
import ParentHome from "../../app/(parent)/parent-home";
import StaffAlerts from "../../app/(staff)/staff-alerts";
import { api } from "../api/client";
import { SosButton } from "../driver/SosButton";
import { FEATURES_OFF, type Features, meKey, resetFeatures } from "../features";
import { initLang, t } from "../i18n";
import en from "../i18n/en.json";
import gu from "../i18n/gu.json";
import hi from "../i18n/hi.json";
import { Button, ErrorBanner, ThemePicker } from "./kit";
import { DARK, ThemeProvider, useTheme } from "./theme";

const mockTabOptions: Record<string, { headerLeft?: () => ReactNode }> = {};
jest.mock("expo-router", () => {
  const Tabs = ({ children }: { children: ReactNode }) => children;
  Tabs.Screen = ({
    name,
    options,
  }: {
    name: string;
    options: { headerLeft?: () => ReactNode };
  }) => {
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
    useLocalSearchParams: () => ({}),
  };
});
jest.mock("../api/auth", () => ({ registerPushToken: jest.fn() }));
jest.mock("expo-camera", () => ({
  CameraView: () => null,
  useCameraPermissions: () => [null, jest.fn()],
}));
jest.mock("expo-location", () => ({}));
jest.mock("expo-task-manager", () => ({ defineTask: jest.fn() }));
jest.mock("../parent/useScreenActive", () => ({ useScreenActive: () => true }));
jest.mock("../api/client", () => ({
  api: { GET: jest.fn(), POST: jest.fn() },
  BASE_URL: "http://test",
}));

const get = api.GET as unknown as ReturnType<typeof jest.fn<(path: string) => Promise<unknown>>>;
const ok = (data: unknown) => Promise.resolve({ data, response: { ok: true, status: 200 } });

const parentHomeData = {
  today: "2026-12-25",
  language: "en",
  children: [
    {
      id: 10,
      name: "Aarav Patel",
      class_name: "4",
      section: "A",
      trips: [
        {
          direction: "to_school",
          route: { id: 1, code: "R1", name: "North Route" },
          stop: { id: 2, name: "Park Gate", planned_offset_s: 600 },
          planned_start: "07:00",
          trip_id: 99,
          status: "started",
          absent: false,
          boarded_at: "2026-12-25T01:40:00Z",
          alighted_at: null,
        },
      ],
    },
  ],
  announcements: [
    {
      id: 5,
      title: "Winter timing",
      body: "Morning bus arrives 10 min later this week.",
      created_at: "2026-12-24T05:30:00Z",
    },
  ],
};

const crewTodayData = {
  trips: [
    {
      id: 42,
      route: { id: 1, code: "R1", name: "North Route", direction: "to_school" },
      bus: "GJ-01-AB-1234",
      planned_start: "07:00",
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

const staffAlertsData = {
  items: [
    {
      id: 7,
      kind: "late_start",
      severity: "high",
      status: "open",
      at: "2026-12-25T02:00:00Z",
      bus: { id: 1, label: "Bus 1" },
      route: { id: 1, label: "R1" },
      student: null,
      acknowledged_by: null,
      resolved_by: null,
      resolution: null,
    },
  ],
};

function serve(me: Partial<Features> | "pending" | "error", language: "en" | "gu" | "hi" = "en") {
  get.mockImplementation((path: string) => {
    if (path === "/api/me") {
      if (me === "pending") return new Promise(() => {});
      if (me === "error")
        return Promise.resolve({ error: {}, response: { ok: false, status: 500 } });
      return ok({ client: "crew_app", features: { ...FEATURES_OFF, ...me } });
    }
    if (path === "/api/parent/home") return ok({ ...parentHomeData, language });
    if (path === "/api/crew/today") return ok(crewTodayData);
    if (path === "/api/school/alerts") return ok(staffAlertsData);
    return Promise.resolve({ error: {}, response: { ok: false, status: 404 } });
  });
}

let qc: QueryClient;
function show(ui: ReactNode) {
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>);
}

async function meSettled(me: "pending" | "settled" = "settled") {
  await waitFor(() => {
    const st = qc.getQueryState(meKey);
    expect(
      me === "pending"
        ? get.mock.calls.some(([p]) => p === "/api/me")
        : Boolean(st && st.status !== "pending"),
    ).toBe(true);
  });
}

beforeEach(() => {
  qc = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
  get.mockReset();
  resetFeatures();
  initLang("en");
  for (const k of Object.keys(mockTabOptions)) delete mockTabOptions[k];
  (router.back as jest.Mock).mockClear();
  (router.replace as jest.Mock).mockClear();
  (router.canGoBack as jest.Mock).mockReturnValue(false);
});

afterEach(() => {
  qc.clear();
  initLang("en");
  jest.restoreAllMocks();
});

describe("SosButton feature switch", () => {
  it.each<"pending" | "error" | Partial<Features>>(["pending", "error", { sos: false }])(
    "returns null when /api/me is %p",
    async (me) => {
      serve(me);
      await show(<SosButton tripId={42} />);
      await meSettled(me === "pending" ? "pending" : "settled");
      expect(screen.queryByText("SOS")).toBeNull();
    },
  );

  it("renders SOS button when /api/me enables sos: true", async () => {
    serve({ sos: true });
    await show(<SosButton tripId={42} />);
    expect(await screen.findByText("SOS")).toBeTruthy();
  });
});

describe("dark mode rendering", () => {
  beforeEach(() => {
    jest.spyOn(RN, "useColorScheme").mockReturnValue("dark");
  });

  it("renders ParentHome with Dark Midnight Royal background #0D1447", async () => {
    serve({});
    await show(<ParentHome />);
    expect(await screen.findByText("Aarav Patel")).toBeTruthy();
    const scroll = screen.getByTestId("page-scroll");
    expect(StyleSheet.flatten(scroll.props.style).backgroundColor).toBe("#0D1447");
  });

  it("renders DriverHome with Dark Midnight Royal background #0D1447", async () => {
    serve({});
    await show(<DriverHome />);
    expect(await screen.findByText("R1 · North Route")).toBeTruthy();
    const scroll = screen.getByTestId("page-scroll");
    expect(StyleSheet.flatten(scroll.props.style).backgroundColor).toBe("#0D1447");
  });

  it("renders StaffAlerts with Dark Midnight Royal background #0D1447", async () => {
    serve({});
    await show(<StaffAlerts />);
    expect(await screen.findByText("Late start")).toBeTruthy();
    const scroll = screen.getByTestId("page-scroll");
    expect(StyleSheet.flatten(scroll.props.style).backgroundColor).toBe("#0D1447");
  });

  it("uses high-contrast dangerBg (#BB232B) on Button kind=danger and SosButton in Dark mode", async () => {
    serve({ sos: true });
    await render(<Button kind="danger" label="pin.signOut" onPress={() => {}} />);
    const dangerBtn = screen.getByRole("button", { name: "Sign out" });
    expect(StyleSheet.flatten(dangerBtn.props.style).backgroundColor).toBe(DARK.dangerBg);
    expect(StyleSheet.flatten(dangerBtn.props.style).backgroundColor).not.toBe(DARK.red);
    expect(StyleSheet.flatten(screen.getByText("Sign out").props.style).color).toBe(
      DARK.dangerOnFill,
    );

    await show(<SosButton tripId={42} />);
    const sosBtn = await screen.findByRole("button", { name: "SOS" });
    expect(StyleSheet.flatten(sosBtn.props.style).backgroundColor).toBe(DARK.dangerBg);
    expect(StyleSheet.flatten(sosBtn.props.style).backgroundColor).not.toBe(DARK.red);
    expect(StyleSheet.flatten(screen.getByText("SOS").props.style).color).toBe(DARK.dangerOnFill);
  });
});

function ThemeProbe() {
  const theme = useTheme();
  return (
    <RN.View testID="probe" style={{ backgroundColor: theme.bg }}>
      <ThemePicker />
    </RN.View>
  );
}

describe("ThemePicker mode switching", () => {
  it("switches between system, dark (#0D1447), and light (#20309A)", async () => {
    jest.spyOn(RN, "useColorScheme").mockReturnValue("light");
    await render(
      <ThemeProvider>
        <ThemeProbe />
      </ThemeProvider>,
    );
    expect(StyleSheet.flatten(screen.getByTestId("probe").props.style).backgroundColor).toBe(
      "#20309A",
    );
    await fireEvent.press(screen.getByText(t("more.themeDark")));
    expect(StyleSheet.flatten(screen.getByTestId("probe").props.style).backgroundColor).toBe(
      "#0D1447",
    );
    await fireEvent.press(screen.getByText(t("more.themeLight")));
    expect(StyleSheet.flatten(screen.getByTestId("probe").props.style).backgroundColor).toBe(
      "#20309A",
    );
  });
});

describe("ParentLayout hidden-screen back button", () => {
  it("falls back to /(parent)/parent-home when canGoBack is false, else calls back()", async () => {
    serve({});
    await show(<ParentLayout />);
    const headerLeft = mockTabOptions["child/[id]"]?.headerLeft;
    if (!headerLeft) throw new Error("headerLeft missing");
    await render(<RN.View>{headerLeft()}</RN.View>);

    await fireEvent.press(screen.getByRole("button", { name: "Back" }));
    expect(router.replace).toHaveBeenCalledWith("/(parent)/parent-home");
    expect(router.back).not.toHaveBeenCalled();

    (router.canGoBack as jest.Mock).mockReturnValue(true);
    await fireEvent.press(screen.getByRole("button", { name: "Back" }));
    expect(router.back).toHaveBeenCalledTimes(1);
  });
});

describe("i18n rendering sanity", () => {
  it("renders ParentHome translated in Gujarati and Hindi", async () => {
    serve({}, "gu");
    const guView = await show(<ParentHome />);
    expect(await screen.findByText(gu["home.markAbsent"])).toBeTruthy();
    await guView.unmount();

    qc.clear();
    serve({}, "hi");
    const hiView = await show(<ParentHome />);
    expect(await screen.findByText(hi["home.markAbsent"])).toBeTruthy();
    await hiView.unmount();
  });
});

describe("light mode rendering", () => {
  beforeEach(() => {
    jest.spyOn(RN, "useColorScheme").mockReturnValue("light");
  });

  it("renders ParentHome with Royal Blue Light background #20309A", async () => {
    serve({});
    await show(<ParentHome />);
    expect(await screen.findByText("Aarav Patel")).toBeTruthy();
    const scroll = screen.getByTestId("page-scroll");
    expect(StyleSheet.flatten(scroll.props.style).backgroundColor).toBe("#20309A");
  });
});

describe("ErrorBanner offline and retry", () => {
  it("shows offline message and triggers onRetry", async () => {
    const onRetry = jest.fn();
    await render(<ErrorBanner error={new Error("Network")} cached={false} onRetry={onRetry} />);
    expect(screen.getByText("You're offline. Pull down to try again.")).toBeTruthy();
    await fireEvent.press(screen.getByText("Try again"));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it("shows cached offline message when data is present", async () => {
    await render(<ErrorBanner error={new Error("Network")} cached={true} />);
    expect(screen.getByText("You're offline. Showing the last update.")).toBeTruthy();
  });
});

describe("i18n key parity", () => {
  it("keeps en.json, gu.json, and hi.json keys identical", () => {
    const enKeys = Object.keys(en).sort();
    const guKeys = Object.keys(gu).sort();
    const hiKeys = Object.keys(hi).sort();
    expect(guKeys).toEqual(enKeys);
    expect(hiKeys).toEqual(enKeys);
  });
});
