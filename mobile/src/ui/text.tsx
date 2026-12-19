// biome-ignore lint/style/noRestrictedImports: the one place the platform Text is wrapped
import { Platform, Text as RNText, StyleSheet, type TextProps } from "react-native";

/**
 * The app's Text: on Android it always names the platform font. Some phones' own system font is measured narrower
 * than it draws, so text without a named font lost its last letters ("07:0", "Coming" for "Coming soon.", M11.4).
 * `bold()` sets the weight; a style's own fontFamily still wins. Lint refuses `Text` from react-native elsewhere.
 */
export function Text({ style, ...props }: TextProps) {
  return <RNText {...props} style={Platform.OS === "android" ? [base.font, style] : style} />;
}

const base = StyleSheet.create({ font: { fontFamily: "sans-serif" } });
