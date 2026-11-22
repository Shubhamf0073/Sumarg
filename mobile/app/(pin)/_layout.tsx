import { Stack } from "expo-router";

/** A driver/attendant on the PIN the school set sees only the change screen (the server refuses the rest). */
export default function PinLayout() {
  return <Stack screenOptions={{ headerShown: false }} />;
}
