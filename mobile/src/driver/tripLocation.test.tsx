import { beforeEach, describe, expect, it, jest } from "@jest/globals";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react-native";
import * as Location from "expo-location";
import * as SecureStore from "expo-secure-store";
import type { ReactNode } from "react";
import { api } from "../api/client";
import { ThemeProvider } from "../ui/theme";
import { CrewTripLocationSync } from "./CrewTripLocationSync";
import {
  type BackgroundDeps,
  buildCrewFixes,
  CREW_TRIP_LOCATION_TASK,
  handleCrewLocationUpdate,
  startCrewTripLocation,
  stopCrewTripLocation,
} from "./tripLocation";

jest.mock("expo-task-manager", () => ({
  defineTask: jest.fn(),
}));
jest.mock("expo-secure-store", () => ({
  getItemAsync: jest.fn(),
  setItemAsync: jest.fn(),
  deleteItemAsync: jest.fn(),
}));
jest.mock("expo-location", () => ({
  Accuracy: { High: 4 },
  getForegroundPermissionsAsync: jest.fn(),
  requestForegroundPermissionsAsync: jest.fn(),
  getBackgroundPermissionsAsync: jest.fn(),
  requestBackgroundPermissionsAsync: jest.fn(),
  hasStartedLocationUpdatesAsync: jest.fn(),
  startLocationUpdatesAsync: jest.fn(),
  stopLocationUpdatesAsync: jest.fn(),
  watchPositionAsync: jest.fn(),
}));
jest.mock("../api/client", () => ({
  api: { GET: jest.fn() },
  BASE_URL: "http://test",
  timedFetch: () => jest.fn(),
}));
jest.mock("@expo/vector-icons/Ionicons", () => () => null);

const loc = (lat: number, lon: number, accuracy: number | null = 12, ts = 1_766_700_000_000) =>
  ({
    timestamp: ts,
    coords: {
      latitude: lat,
      longitude: lon,
      accuracy,
      altitude: null,
      altitudeAccuracy: null,
      heading: null,
      speed: null,
    },
  }) as Location.LocationObject;

describe("buildCrewFixes", () => {
  it("drops null-island and coarse (>200 m) samples and caps at 20 newest fixes", () => {
    const many = Array.from({ length: 25 }, (_, i) =>
      loc(23.03 + i * 0.0001, 72.58, 15, 1_766_700_000_000 + i * 1000),
    );
    const got = buildCrewFixes([loc(0, 0, 5), loc(23.04, 72.59, 350), ...many]);
    expect(got).toHaveLength(20);
    expect(got[0]?.at).toBe(new Date(1_766_700_005_000).toISOString());
    expect(got[19]?.at).toBe(new Date(1_766_700_024_000).toISOString());
  });
});

describe("handleCrewLocationUpdate", () => {
  const mkDeps = (store: Record<string, string>, status = 200) => {
    const fetchFn = jest
      .fn<(req: Request) => Promise<Response>>()
      .mockResolvedValue({ status } as Response);
    const stopTask = jest.fn<() => Promise<void>>().mockResolvedValue(undefined);
    const dropSession = jest.fn<() => Promise<void>>().mockResolvedValue(undefined);
    const deps: BackgroundDeps = {
      getItem: async (k) => store[k] ?? null,
      setItem: async (k, v) => {
        store[k] = v;
      },
      deleteItem: async (k) => {
        delete store[k];
      },
      getInstallId: async () => "install-1234567890abcdef",
      fetchFn,
      stopTask,
      dropSession,
      baseUrl: "http://test",
    };
    return { deps, store, fetchFn, stopTask, dropSession };
  };

  it("posts fixes for a signed-in crew session on an active trip", async () => {
    const { deps, fetchFn, stopTask } = mkDeps({
      "sumarg.session": JSON.stringify({ token: "1.tok", principal: "driver" }),
      "sumarg.crew.activeTrip": JSON.stringify({ tripId: 42, token: "1.tok" }),
    });
    await handleCrewLocationUpdate([loc(23.03, 72.58, 10)], deps);
    expect(fetchFn).toHaveBeenCalledTimes(1);
    const req = fetchFn.mock.calls[0]?.[0];
    expect(req?.url).toBe("http://test/api/crew/trips/42/positions");
    expect(req?.headers.get("Authorization")).toBe("Bearer 1.tok");
    expect(req?.headers.get("X-Install-Id")).toBe("install-1234567890abcdef");
    expect(stopTask).not.toHaveBeenCalled();
  });

  it("refuses and stops task for parent, staff, or unrotated-PIN sessions", async () => {
    for (const s of [
      { token: "1.p", principal: "parent" },
      { token: "1.s", principal: "staff" },
      { token: "1.d", principal: "driver", mustChangePin: true },
    ]) {
      const { deps, fetchFn, stopTask } = mkDeps({
        "sumarg.session": JSON.stringify(s),
        "sumarg.crew.activeTrip": JSON.stringify({ tripId: 42, token: s.token }),
      });
      await handleCrewLocationUpdate([loc(23.03, 72.58, 10)], deps);
      expect(fetchFn).not.toHaveBeenCalled();
      expect(stopTask).toHaveBeenCalledTimes(1);
    }
  });

  it("discards another crew session's buffered fixes and stops stale task on token swap", async () => {
    const { deps, fetchFn, stopTask } = mkDeps({
      "sumarg.session": JSON.stringify({ token: "1.tokB", principal: "driver" }),
      "sumarg.crew.activeTrip": JSON.stringify({ tripId: 42, token: "1.tokA" }),
      "sumarg.crew.pendingFixes": JSON.stringify({
        tripId: 42,
        token: "1.tokA",
        fixes: [{ at: "2026-12-26T02:00:00.000Z", lat: 23.03, lon: 72.58 }],
      }),
    });
    await handleCrewLocationUpdate([loc(23.04, 72.59, 10)], deps);
    expect(fetchFn).not.toHaveBeenCalled();
    expect(stopTask).toHaveBeenCalledTimes(1);
  });

  it("stops background updates and clears pending buffer on 403, 404, 409, and 423", async () => {
    for (const status of [403, 404, 409, 423]) {
      const store: Record<string, string> = {
        "sumarg.session": JSON.stringify({ token: "1.tok", principal: "driver" }),
        "sumarg.crew.activeTrip": JSON.stringify({ tripId: 42, token: "1.tok" }),
        "sumarg.crew.pendingFixes": JSON.stringify({
          tripId: 42,
          token: "1.tok",
          fixes: [{ at: "2026-12-26T02:00:00.000Z", lat: 23.03, lon: 72.58 }],
        }),
      };
      const { deps, stopTask, dropSession } = mkDeps(store, status);
      await handleCrewLocationUpdate([loc(23.03, 72.58, 10)], deps);
      expect(stopTask).toHaveBeenCalledTimes(1);
      expect(dropSession).not.toHaveBeenCalled();
      expect(store["sumarg.crew.pendingFixes"]).toBeUndefined();
    }
  });

  it("buffers fixes on transient network failure and flushes them on the next upload", async () => {
    const store: Record<string, string> = {
      "sumarg.session": JSON.stringify({ token: "1.tok", principal: "driver" }),
      "sumarg.crew.activeTrip": JSON.stringify({ tripId: 42, token: "1.tok" }),
    };
    const { deps, fetchFn } = mkDeps(store, 200);
    fetchFn.mockRejectedValueOnce(new TypeError("Network request failed"));

    await handleCrewLocationUpdate([loc(23.03, 72.58, 10, 1_766_700_000_000)], deps);
    expect(store["sumarg.crew.pendingFixes"]).toBeTruthy();

    await handleCrewLocationUpdate([loc(23.031, 72.581, 12, 1_766_700_030_000)], deps);
    expect(fetchFn).toHaveBeenCalledTimes(2);
    const secondReq = fetchFn.mock.calls[1]?.[0];
    expect(secondReq).toBeDefined();
    const body = JSON.parse(await (secondReq as Request).text()) as {
      fixes: Array<{ lat: number }>;
    };
    expect(body.fixes.map((f) => f.lat)).toEqual([23.03, 23.031]);
    expect(store["sumarg.crew.pendingFixes"]).toBeUndefined();
  });

  it("stops task and drops session on 401", async () => {
    const { deps, stopTask, dropSession } = mkDeps(
      {
        "sumarg.session": JSON.stringify({ token: "1.tok", principal: "driver" }),
        "sumarg.crew.activeTrip": JSON.stringify({ tripId: 42, token: "1.tok" }),
      },
      401,
    );
    await handleCrewLocationUpdate([loc(23.03, 72.58, 10)], deps);
    expect(stopTask).toHaveBeenCalledTimes(1);
    expect(dropSession).toHaveBeenCalledTimes(1);
  });
});

describe("CrewTripLocationSync", () => {
  const get = api.GET as unknown as ReturnType<typeof jest.fn<(path: string) => Promise<unknown>>>;

  beforeEach(() => {
    jest.clearAllMocks();
    (
      Location.hasStartedLocationUpdatesAsync as jest.Mock<() => Promise<boolean>>
    ).mockResolvedValue(false);
    (Location.stopLocationUpdatesAsync as jest.Mock<() => Promise<void>>).mockResolvedValue(
      undefined,
    );
    (Location.startLocationUpdatesAsync as jest.Mock<() => Promise<void>>).mockResolvedValue(
      undefined,
    );
    (
      SecureStore.getItemAsync as unknown as jest.Mock<(k: string) => Promise<string | null>>
    ).mockImplementation(async (k: string) =>
      k === "sumarg.session" ? JSON.stringify({ token: "1.tok", principal: "driver" }) : null,
    );
    (SecureStore.setItemAsync as jest.Mock<() => Promise<void>>).mockResolvedValue(undefined);
    (SecureStore.deleteItemAsync as jest.Mock<() => Promise<void>>).mockResolvedValue(undefined);
  });

  const wrap = (ui: ReactNode) => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    return render(
      <QueryClientProvider client={qc}>
        <ThemeProvider>{ui}</ThemeProvider>
      </QueryClientProvider>,
    );
  };

  it("shows Prominent Disclosure before requesting permissions and starts background task on Accept", async () => {
    get.mockResolvedValue({
      data: { trips: [{ id: 99, status: "started" }] },
      response: { ok: true, status: 200 },
    });
    const getFg = Location.getForegroundPermissionsAsync as unknown as jest.Mock<
      () => Promise<{ granted: boolean }>
    >;
    const reqFg = Location.requestForegroundPermissionsAsync as unknown as jest.Mock<
      () => Promise<{ granted: boolean }>
    >;
    const getBg = Location.getBackgroundPermissionsAsync as unknown as jest.Mock<
      () => Promise<{ granted: boolean }>
    >;
    const reqBg = Location.requestBackgroundPermissionsAsync as unknown as jest.Mock<
      () => Promise<{ granted: boolean }>
    >;
    getFg
      .mockResolvedValueOnce({ granted: false })
      .mockResolvedValueOnce({ granted: false })
      .mockResolvedValue({ granted: true });
    reqFg.mockResolvedValue({ granted: true });
    getBg.mockResolvedValueOnce({ granted: false }).mockResolvedValue({ granted: true });
    reqBg.mockResolvedValue({ granted: true });

    await wrap(<CrewTripLocationSync />);
    await waitFor(() => expect(screen.getByText("Allow location to auto-end trips")).toBeTruthy());
    expect(Location.requestForegroundPermissionsAsync).not.toHaveBeenCalled();

    await fireEvent.press(screen.getByText("Continue"));
    await waitFor(() =>
      expect(Location.startLocationUpdatesAsync).toHaveBeenCalledWith(
        CREW_TRIP_LOCATION_TASK,
        expect.objectContaining({
          timeInterval: 30_000,
          distanceInterval: 20,
          showsBackgroundLocationIndicator: true,
        }),
      ),
    );
  });

  it("serialises concurrent stop and start so back-to-back trip start is not killed", async () => {
    const order: string[] = [];
    let isRunning = true;
    (
      Location.getForegroundPermissionsAsync as unknown as jest.Mock<
        () => Promise<{ granted: boolean }>
      >
    ).mockResolvedValue({ granted: true });
    (
      Location.getBackgroundPermissionsAsync as unknown as jest.Mock<
        () => Promise<{ granted: boolean }>
      >
    ).mockResolvedValue({ granted: true });
    (
      Location.hasStartedLocationUpdatesAsync as unknown as jest.Mock<() => Promise<boolean>>
    ).mockImplementation(async () => isRunning);
    (
      Location.stopLocationUpdatesAsync as unknown as jest.Mock<() => Promise<void>>
    ).mockImplementation(async () => {
      order.push("stop");
      isRunning = false;
    });
    (
      Location.startLocationUpdatesAsync as unknown as jest.Mock<() => Promise<void>>
    ).mockImplementation(async () => {
      order.push("start");
      isRunning = true;
    });

    await Promise.all([stopCrewTripLocation(), startCrewTripLocation(105)]);
    expect(order).toEqual(["stop", "start"]);
    expect(isRunning).toBe(true);
  });

  it("stops background location when no trip is running", async () => {
    get.mockResolvedValue({
      data: { trips: [{ id: 99, status: "completed" }] },
      response: { ok: true, status: 200 },
    });
    (
      Location.hasStartedLocationUpdatesAsync as jest.Mock<() => Promise<boolean>>
    ).mockResolvedValue(true);

    await wrap(<CrewTripLocationSync />);
    await waitFor(() =>
      expect(Location.stopLocationUpdatesAsync).toHaveBeenCalledWith(CREW_TRIP_LOCATION_TASK),
    );
    expect(SecureStore.deleteItemAsync).toHaveBeenCalledWith("sumarg.crew.activeTrip");
  });
});
