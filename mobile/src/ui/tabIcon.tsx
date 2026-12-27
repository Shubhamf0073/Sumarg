import Ionicons from "@expo/vector-icons/Ionicons";
import type { ComponentProps } from "react";
import type { ColorValue } from "react-native";

type Name = ComponentProps<typeof Ionicons>["name"];

/**
 * A tab bar icon: filled when the tab is open, outline otherwise. Without one, Android drew a placeholder box over
 * every tab label (M11.4).
 */
export function tabIcon(name: string) {
  return ({ focused, color, size }: { focused: boolean; color: ColorValue; size: number }) => (
    <Ionicons
      name={(focused ? name : `${name}-outline`) as Name}
      color={typeof color === "string" ? color : undefined}
      size={size}
    />
  );
}
