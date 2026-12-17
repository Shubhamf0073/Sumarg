import type { ConfigContext, ExpoConfig } from "expo/config";

/**
 * Build-time values that must not live in git (docs/15 §3, docs/06 §5). On EAS they are environment variables of
 * the `previasoftwares/sumarg` project:
 *   GOOGLE_SERVICES_JSON       file variable → path of google-services.json (Firebase, Android)
 *   GOOGLE_SERVICE_INFO_PLIST  file variable → path of GoogleService-Info.plist (Firebase, iOS)
 *   ANDROID_MAPS_API_KEY       secret → Maps SDK for Android key (package + SHA-1 restricted)
 *   IOS_MAPS_API_KEY           secret → Maps SDK for iOS key (bundle id restricted)
 * Locally the Firebase files are read from mobile/ (git-ignored); missing Maps keys leave the map blank.
 * Everything else stays in app.json.
 */
export default ({ config }: ConfigContext): ExpoConfig => {
  const env = process.env;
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
