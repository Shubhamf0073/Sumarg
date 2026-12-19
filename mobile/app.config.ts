import type { ConfigContext, ExpoConfig } from "expo/config";

/** Config plugins that need Firebase's files at build time (docs/15 §4). */
const FIREBASE_PLUGINS = new Set([
  "@react-native-firebase/app",
  "@react-native-firebase/messaging",
]);

function pluginName(p: NonNullable<ExpoConfig["plugins"]>[number]): string {
  return Array.isArray(p) ? String(p[0]) : String(p);
}

/**
 * Build-time values that must not live in git (docs/15 §3, docs/06 §5). On EAS they are environment variables of
 * the `previasoftwares-in/sumarg` project:
 *   GOOGLE_SERVICES_JSON       file variable → path of google-services.json (Firebase, Android)
 *   GOOGLE_SERVICE_INFO_PLIST  file variable → path of GoogleService-Info.plist (Firebase, iOS)
 *   ANDROID_MAPS_API_KEY       secret → Maps SDK for Android key (package + SHA-1 restricted)
 *   IOS_MAPS_API_KEY           secret → Maps SDK for iOS key (bundle id restricted)
 * Locally the Firebase files are read from mobile/ (git-ignored); missing Maps keys leave the map blank.
 * Everything else stays in app.json.
 *
 * APP_VARIANT=staging (the `staging` profile in eas.json, M11.3) builds the viewers' demo app: its own name and app
 * id, so it installs next to the real app, and no Firebase. The staging server sends no pushes (APP_ENV=staging
 * refuses FCM, docs/06 §10), and the production Firebase files are registered for the production id only.
 */
export default ({ config }: ConfigContext): ExpoConfig => {
  const env = process.env;
  if (env.APP_VARIANT === "staging") {
    const id = "com.previasoftwares.sumarg.staging";
    return {
      ...config,
      name: "Sumarg Staging",
      slug: config.slug ?? "sumarg",
      scheme: "sumarg-staging",
      plugins: (config.plugins ?? []).filter((p) => !FIREBASE_PLUGINS.has(pluginName(p))),
      ios: {
        ...config.ios,
        bundleIdentifier: id,
        config: { ...config.ios?.config, googleMapsApiKey: env.IOS_MAPS_API_KEY ?? "" },
      },
      android: {
        ...config.android,
        package: id,
        config: {
          ...config.android?.config,
          googleMaps: { apiKey: env.ANDROID_MAPS_API_KEY ?? "" },
        },
      },
    };
  }
  return {
    ...config,
    name: config.name ?? "Sumarg",
    slug: config.slug ?? "sumarg",
    ios: {
      ...config.ios,
      googleServicesFile: env.GOOGLE_SERVICE_INFO_PLIST ?? "./GoogleService-Info.plist",
      config: { ...config.ios?.config, googleMapsApiKey: env.IOS_MAPS_API_KEY ?? "" },
    },
    android: {
      ...config.android,
      googleServicesFile: env.GOOGLE_SERVICES_JSON ?? "./google-services.json",
      config: { ...config.android?.config, googleMaps: { apiKey: env.ANDROID_MAPS_API_KEY ?? "" } },
    },
  };
};
