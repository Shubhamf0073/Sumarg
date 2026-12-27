import { useFocusEffect } from "expo-router";
import { useCallback, useEffect, useState } from "react";
import { AppState, type AppStateStatus } from "react-native";

/** Live screens poll only while both hold: no polling behind another tab or with the app in the background. */
export function pollingAllowed(focused: boolean, app: AppStateStatus): boolean {
  return focused && app === "active";
}

/** True while this screen is focused and the app is in front (docs: live polls only on a focused live screen). */
export function useScreenActive(): boolean {
  const [focused, setFocused] = useState(false);
  const [app, setApp] = useState<AppStateStatus>(
    (AppState.currentState as AppStateStatus | null | undefined) ?? "active",
  );

  useFocusEffect(
    useCallback(() => {
      setFocused(true);
      return () => setFocused(false);
    }, []),
  );

  useEffect(() => {
    const sub = AppState.addEventListener("change", setApp);
    return () => sub.remove();
  }, []);

  return pollingAllowed(focused, app);
}
