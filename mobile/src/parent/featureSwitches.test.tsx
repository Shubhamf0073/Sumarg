import { afterEach, beforeEach, describe, expect, it, jest } from "@jest/globals";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react-native";
import type { ReactNode } from "react";
import ParentLayout from "../../app/(parent)/_layout";
import ChildScreen from "../../app/(parent)/child/[id]";
import Tracking from "../../app/(parent)/tracking";
import TripScreen from "../../app/(parent)/trip/[id]";
import { api } from "../api/client";
import { currentFeatures, FEATURES_OFF, type Features, meKey, resetFeatures } from "../features";

/**
 * M8R.11: what Rev R can't back (live location, boarding photos) stays hidden until the server's /api/me turns it on
 * for the school — off while it loads and when it fails. Only the HTTP client is faked; useFeatures is the real one.
 */

const mockScreens: Record<string, { href?: null }> = {};
const mockRedirects: string[] = [];
jest.mock("expo-router", () => {
  const Tabs = ({ children }: { children: ReactNode }) => children;
  Tabs.Screen = ({ name, options }: { name: string; options: { href?: null } }) => {
    mockScreens[name] = options;
    return null;
  };
  const Redirect = ({ href }: { href: string }) => {
    mockRedirects.push(href);
    return null;
  };
  return { Tabs, Redirect, router: { push: jest.fn() }, useLocalSearchParams: () => ({ id: "7" }) };
});
jest.mock("react-native-maps", () => ({}));
jest.mock("../api/auth", () => ({ registerPushToken: jest.fn() }));
jest.mock("../api/client", () => ({ api: { GET: jest.fn() }, BASE_URL: "http://test" }));

const get = api.GET as unknown as ReturnType<typeof jest.fn<(path: string) => Promise<unknown>>>;

const ok = (data: unknown) => Promise.resolve({ data, response: { ok: true, status: 200 } });

const child = {
  id: 7,
  name: "Student-7",
  class_name: "4",
  section: "B",
  routes: [],
  guardians: [],
  absences: [],
  boardings: [
    {
      id: 1,
      trip_id: 3,
      kind: "board",
      method: "rfid",
      at: "2026-12-18T02:30:00Z",
      stop_name: null,
      has_photo: true,
    },
    {
      id: 2,
      trip_id: 3,
      kind: "alight",
      method: "rfid",
      at: "2026-12-18T03:10:00Z",
      stop_name: "Stop-2",
      has_photo: false,
    },
  ],
};

const trip = {
  id: 3,
  service_date: "2026-12-18",
  status: "completed",
  started_at: "2026-12-18T02:20:00Z",
  ended_at: "2026-12-18T03:20:00Z",
  polyline: null,
  route: { id: 1, code: "R1", name: "Route-1", direction: "to_school" },
  bus: { id: 1, registration: "Bus-1" },
  stops: [],
  children: [
    {
      id: 7,
      name: "Student-7",
      stop_id: null,
      events: [
        {
          boarding_id: 1,
          kind: "board",
          method: "rfid",
          at: "2026-12-18T02:30:00Z",
          stop_id: null,
          has_photo: true,
        },
      ],
    },
  ],
};

/** /api/me answers with `me`: features, a never-settling promise (still loading) or an error. */
function serve(me: Partial<Features> | "pending" | "error") {
  get.mockImplementation((path: string) => {
    if (path === "/api/me") {
      if (me === "pending") return new Promise(() => {});
      if (me === "error")
        return Promise.resolve({ error: {}, response: { ok: false, status: 500 } });
      return ok({ client: "parent_app", features: { ...FEATURES_OFF, ...me } });
    }
    if (path === "/api/parent/children/{id}") return ok(child);
    if (path === "/api/parent/trips/{id}") return ok(trip);
    return Promise.resolve({ error: {}, response: { ok: false, status: 404 } });
  });
}

let qc: QueryClient;
function show(ui: ReactNode) {
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>);
}
/** Waits until /api/me has settled (or, for "pending", been asked), so a hidden thing is hidden for good. */
async function meSettled(me: "pending" | "settled" = "settled") {
  await waitFor(() => {
    const st = qc.getQueryState(meKey);
    expect(
      me === "pending"
        ? get.mock.calls.some(([p]) => p === "/api/me")
        : st && st.status !== "pending",
    ).toBe(true);
  });
}

beforeEach(() => {
  qc = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } }); // no gc timers left behind after unmount;
  get.mockReset();
  resetFeatures();
  for (const k of Object.keys(mockScreens)) delete mockScreens[k];
  mockRedirects.length = 0;
});
afterEach(() => qc.clear());

describe("parent Tracking tab", () => {
  it.each<"pending" | "error" | Partial<Features>>(["pending", "error", {}])(
    "is hidden while /api/me is %p",
    async (me) => {
      serve(me);
      await show(<ParentLayout />);
      await meSettled(me === "pending" ? "pending" : "settled");
      expect(mockScreens.tracking?.href).toBeNull();
    },
  );

  it("shows when the school has live location", async () => {
    serve({ live_location: true });
    await show(<ParentLayout />);
    await waitFor(() => expect(mockScreens.tracking?.href).toBeUndefined());
    expect(currentFeatures().live_location).toBe(true); // a tapped "tracking" push opens the live map too
  });
});

describe("tracking screen", () => {
  it("sends a parent home when something routes to it with live location off", async () => {
    serve({});
    await show(<Tracking />);
    await meSettled();
    expect(mockRedirects).toContain("/(parent)/parent-home");
  });
});

describe("child card boardings", () => {
  it("shows stop names the server matched, but no 'away from a stop' and no photo links while off", async () => {
    serve({});
    await show(<ChildScreen />);
    await screen.findByText("Stop-2");
    await meSettled();
    expect(screen.queryByText("Away from a stop")).toBeNull();
    expect(screen.queryByText("View photo")).toBeNull();
  });

  it("stays hidden while /api/me fails", async () => {
    serve("error");
    await show(<ChildScreen />);
    await screen.findByText("Stop-2");
    await meSettled();
    expect(screen.queryByText("Away from a stop")).toBeNull();
    expect(screen.queryByText("View photo")).toBeNull();
  });

  it("shows 'away from a stop' with live location and the photo link with boarding photos", async () => {
    serve({ live_location: true, boarding_photos: true });
    await show(<ChildScreen />);
    expect(await screen.findByText("Away from a stop")).toBeTruthy();
    expect(screen.getAllByText("View photo")).toHaveLength(1); // only the boarding that has a photo
  });
});

describe("trip view", () => {
  it("lists events as 'On and off the bus' with no photo links while off", async () => {
    serve({});
    await show(<TripScreen />);
    expect(await screen.findByText("On and off the bus")).toBeTruthy();
    await meSettled();
    expect(screen.queryByText("Away from stops")).toBeNull();
    expect(screen.queryByText("View photo")).toBeNull();
  });

  it("says 'Away from stops' and links photos when both are on", async () => {
    serve({ live_location: true, boarding_photos: true });
    await show(<TripScreen />);
    expect(await screen.findByText("Away from stops")).toBeTruthy();
    expect(screen.getAllByText("View photo")).toHaveLength(1);
  });
});
