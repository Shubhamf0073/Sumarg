import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import * as Notifications from "expo-notifications";
import { router, Slot, useRootNavigationState, useSegments } from "expo-router";
import { useEffect, useRef } from "react";
import { StatusBar } from "react-native";
import { stopCrewTripLocation } from "../src/driver/tripLocation";
import { resetFeatures } from "../src/features";
import { initLang, useLang } from "../src/i18n";
import { createChannels, initPushHandler } from "../src/push/setup";
import { tapTarget } from "../src/push/target";
import { homeGroup, redirectTarget } from "../src/session/principal";
import { loadSession, useSession } from "../src/session/store";
import { ThemeProvider, useTheme } from "../src/ui/theme";

const queryClient = new QueryClient({
  defaultOptions: { queries: { staleTime: 15_000, retry: 1, refetchOnWindowFocus: false } },
});

initLang();
initPushHandler();

/** The session's principal decides which group a signed-in user may be in (`redirectTarget`). */
function Gate() {
  const { ready, session } = useSession();
  const group = useSegments()[0];
  const lang = useLang();
  const theme = useTheme();
  const wanted = homeGroup(session);

  // Whenever the session goes away — sign-out, or the server ending it (401, a staff password reset) — nothing the
  // last user loaded may show to whoever signs in next on this phone (M8R.27 review). Also stop any crew background
  // location task if the session ends or switches away from an active crew principal (M8R.30).
  const token = session?.token ?? null;
  const principal = session?.principal ?? null;
  const mustChangePin = Boolean(session?.mustChangePin);
  useEffect(() => {
    if (ready && !token) {
      queryClient.clear();
      resetFeatures();
    }
    if (ready && (!token || principal !== "driver" || mustChangePin)) {
      void stopCrewTripLocation();
    }
  }, [ready, token, principal, mustChangePin]);

  // A tapped push (app in the background, or the tap that started it) opens the screen it names, once the Gate has
  // put the user in their group. Each tap is followed once; a tap that opens nothing is dropped.
  const tap = Notifications.useLastNotificationResponse();
  const followed = useRef<string | null>(null);
  useEffect(() => {
    if (!ready || !tap || group !== wanted) return;
    const id = tap.notification.request.identifier;
    if (followed.current === id) return;
    followed.current = id;
    Notifications.clearLastNotificationResponse();
    const link = tapTarget(tap.notification.request, session);
    if (link) router.push(link as Parameters<typeof router.push>[0]);
  }, [ready, tap, group, wanted, session]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: re-create the channels so their names follow the language
  useEffect(() => {
    void createChannels();
  }, [lang]);

  // The navigator must be on screen from the first render: expo-router cannot navigate before it mounts, and a
  // root layout that rendered only a <Redirect> left a built app on "Unmatched Route" for `/` (M11.3, 2026-12-19).
  // So the Slot always renders, and the move to the user's group waits for the session and the navigator.
  const navigatorReady = Boolean(useRootNavigationState()?.key);
  const target = redirectTarget(ready, navigatorReady, session, group);
  useEffect(() => {
    if (target) router.replace(target);
  }, [target]);

  // Deep Navy headers (#19235B Light / #0D111E Dark) use white status-bar icons; Light auth/pin porcelain uses dark icons.
  const lightPorcelainHeader = !theme.dark && (group === "(auth)" || group === "(pin)");
  return (
    <>
      <StatusBar barStyle={lightPorcelainHeader ? "dark-content" : "light-content"} />
      <Slot key={lang} />
    </>
  );
}

export default function RootLayout() {
  useEffect(() => {
    void loadSession();
  }, []);

  return (
    <QueryClientProvider client={queryClient}>
      <ThemeProvider>
        <Gate />
      </ThemeProvider>
    </QueryClientProvider>
  );
}
