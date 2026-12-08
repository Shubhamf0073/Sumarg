import { importLibrary, setOptions } from "@googlemaps/js-api-loader";

let keySet = false;

/**
 * Loads Maps JavaScript once per page with the server-provided browser key. setOptions may only
 * run once per page, so every map (route editor, live board) loads through here.
 */
export function loadMaps(key: string) {
  if (!keySet) {
    setOptions({ key, v: "weekly" });
    keySet = true;
  }
  return Promise.all([importLibrary("maps"), importLibrary("marker"), importLibrary("geometry")]);
}
