import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import * as Notifications from "expo-notifications";
import { router, Slot, useRootNavigationState, useSegments } from "expo-router";
import { useEffect, useRef } from "react";
import { StatusBar } from "react-native";
import { resetFeatures } from "../src/features";
import { initLang, useLang } from "../src/i18n";
import { createChannels, initPushHandler } from "../src/push/setup";
import { tapTarget } from "../src/push/target";
import { homeGroup, redirectTarget } from "../src/session/principal";
import { loadSession, useSession } from "../src/session/store";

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
  const wanted = homeGroup(session);

  // Whenever the session goes away — sign-out, or the server ending it (401, a staff password reset) — nothing the
  // last user loaded may show to whoever signs in next on this phone (M8R.27 review).
  const token = session?.token ?? null;
  useEffect(() => {
    if (ready && !token) {
      queryClient.clear();
      resetFeatures();
    }
  }, [ready, token]);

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

  // The app is light-only (app.json `userInterfaceStyle: light`, `androidStatusBar.barStyle: dark-content`): its
  // colours are fixed, so the clock and signal icons are dark in the phone's light and dark mode alike. Expo's
  // Android default is white icons, which this runtime setting alone did not override (M11.4). A language change
  // re-renders every screen.
  return (
    <>
      <StatusBar barStyle="dark-content" />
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
      <Gate />
    </QueryClientProvider>
  );
}
