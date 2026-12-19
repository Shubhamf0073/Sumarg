import { Platform, type TextStyle } from "react-native";

/**
 * Bold text that Android does not clip. Some Android phones' own system font is measured narrower than it draws in
 * bold, so the last letters were cut off ("Breakdow", "07:0" on the first staging APK, M11.4). Naming the platform
 * font makes React Native measure and draw the same typeface. iOS is unaffected.
 */
export function bold(weight: "400" | "600" | "700" | "800"): TextStyle {
  return Platform.OS === "android"
    ? { fontFamily: "sans-serif", fontWeight: weight }
    : { fontWeight: weight };
}
