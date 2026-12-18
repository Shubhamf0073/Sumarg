import { describe, expect, it } from "@jest/globals";
import type { ExpoConfig } from "expo/config";
import appConfig from "../../app.config";
import appJson from "../../app.json";
import eas from "../../eas.json";

const base = appJson.expo as ExpoConfig;
const firebase = ["@react-native-firebase/app", "@react-native-firebase/messaging"];

const VARS = [
  "APP_VARIANT",
  "GOOGLE_SERVICES_JSON",
  "GOOGLE_SERVICE_INFO_PLIST",
  "ANDROID_MAPS_API_KEY",
  "IOS_MAPS_API_KEY",
];

function resolve(env: Record<string, string>): ExpoConfig {
  const saved = VARS.map((k) => [k, process.env[k]] as const);
  try {
    for (const k of VARS) delete process.env[k];
    Object.assign(process.env, env);
    return appConfig({ config: base, projectRoot: "." } as Parameters<typeof appConfig>[0]);
  } finally {
    for (const [k, v] of saved) {
      if (v === undefined) delete process.env[k];
      else process.env[k] = v;
    }
  }
}

function plugins(c: ExpoConfig): string[] {
  return (c.plugins ?? []).map((p) => (Array.isArray(p) ? String(p[0]) : String(p)));
}

describe("app.config", () => {
  it("keeps the production app and its Firebase setup without a variant", () => {
    const c = resolve({});
    expect(c.name).toBe("Sumarg");
    expect(c.android?.package).toBe("com.previasoftwares.sumarg");
    expect(c.ios?.bundleIdentifier).toBe("com.previasoftwares.sumarg");
    expect(c.android?.googleServicesFile).toBe("./google-services.json");
    expect(c.ios?.googleServicesFile).toBe("./GoogleService-Info.plist");
    expect(plugins(c)).toEqual(expect.arrayContaining(firebase));
  });

  it("reads the Firebase files from EAS variables in production", () => {
    const c = resolve({
      GOOGLE_SERVICES_JSON: "/eas/g.json",
      GOOGLE_SERVICE_INFO_PLIST: "/eas/g.plist",
    });
    expect(c.android?.googleServicesFile).toBe("/eas/g.json");
    expect(c.ios?.googleServicesFile).toBe("/eas/g.plist");
  });

  it("builds staging under its own id with no Firebase, even when Firebase files are set", () => {
    const c = resolve({ APP_VARIANT: "staging", GOOGLE_SERVICES_JSON: "/eas/g.json" });
    expect(c.name).toBe("Sumarg Staging");
    expect(c.scheme).toBe("sumarg-staging");
    expect(c.android?.package).toBe("com.previasoftwares.sumarg.staging");
    expect(c.ios?.bundleIdentifier).toBe("com.previasoftwares.sumarg.staging");
    expect(c.android?.googleServicesFile).toBeUndefined();
    expect(c.ios?.googleServicesFile).toBeUndefined();
    for (const p of firebase) expect(plugins(c)).not.toContain(p);
    expect(plugins(c)).toEqual(expect.arrayContaining(["expo-router", "expo-notifications"]));
  });
});

describe("eas.json", () => {
  it("points staging at the staging API, internally, without production secrets", () => {
    const s = eas.build.staging;
    expect(s.env.APP_VARIANT).toBe("staging");
    expect(s.env.EXPO_PUBLIC_API_URL).toBe("https://staging-sumarg.previasoftwares.com");
    expect(s.environment).toBe("preview");
    expect(s.distribution).toBe("internal");
    expect(s).not.toHaveProperty("extends");
  });

  it("keeps preview and production on the production API", () => {
    expect(eas.build.base.env.EXPO_PUBLIC_API_URL).toBe("https://sumarg.previasoftwares.com");
    expect(eas.build.preview.extends).toBe("base");
    expect(eas.build.production.extends).toBe("base");
  });
});
