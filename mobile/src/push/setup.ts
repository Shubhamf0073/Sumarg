import * as Notifications from "expo-notifications";
import { Platform } from "react-native";
import { t } from "../i18n";

/**
 * A push that arrives while the app is open shows as a banner and stays in the list, without sound: the screen the
 * parent is looking at refreshes on its own. In the background the system shows it (FCM `notification` payload).
 */
export function initPushHandler(): void {
  Notifications.setNotificationHandler({
    handleNotification: async () => ({
      shouldShowBanner: true,
      shouldShowList: true,
      shouldPlaySound: false,
      shouldSetBadge: false,
    }),
  });
}

/**
 * The Android channels the sender names (docs/05 §6): `trip` (parents, default), `alerts` (staff), `sos` (high, the
 * system's default sound). Created at every start, before any push, and again on a language change so Android's
 * settings show the names in the app's language. iOS has no channels.
 */
export async function createChannels(): Promise<void> {
  if (Platform.OS !== "android") return;
  try {
    await Promise.all([
      Notifications.setNotificationChannelAsync("trip", {
        name: t("push.channel.trip"),
        importance: Notifications.AndroidImportance.DEFAULT,
      }),
      Notifications.setNotificationChannelAsync("alerts", {
        name: t("push.channel.alerts"),
        importance: Notifications.AndroidImportance.DEFAULT,
      }),
      Notifications.setNotificationChannelAsync("sos", {
        name: t("push.channel.sos"),
        importance: Notifications.AndroidImportance.HIGH,
        vibrationPattern: [0, 500, 250, 500],
      }),
    ]);
  } catch {
    // notifications unavailable on this device: pushes fall back to Android's default channel
  }
}
