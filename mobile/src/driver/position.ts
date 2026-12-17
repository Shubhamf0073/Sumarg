import * as Location from "expo-location";

/**
 * The phone's last known position for an SOS or a manual mark on a running trip, or nothing. Never asks for the
 * permission unless `ask` (SOS only): crew location is used only for these actions, never tracked (docs/07 §3).
 */
export async function phonePosition(
  ask = false,
): Promise<{ lat: number; lon: number } | undefined> {
  try {
    let perm = await Location.getForegroundPermissionsAsync();
    if (!perm.granted && ask && perm.canAskAgain)
      perm = await Location.requestForegroundPermissionsAsync();
    if (!perm.granted) return undefined;
    const p = await Location.getLastKnownPositionAsync({ maxAge: 120_000 });
    return p ? { lat: p.coords.latitude, lon: p.coords.longitude } : undefined;
  } catch {
    return undefined; // the server uses the bus's last fix
  }
}
