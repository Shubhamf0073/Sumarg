// Firebase app & messaging are linked on iOS only, for the FCM token (M5.3). On Android, expo-notifications already
// gives an FCM token and receives pushes through its own messaging service; a second service would take foreground
// messages away from it, and keyless staging APKs omit google-services.json.
// react-native-maps is unused (live maps use keyless OsmMapView in src/ui/osm-map.tsx), so disable native autolinking
// on both platforms to keep RNMapsSpecs out of keyless builds.
module.exports = {
  dependencies: {
    "@react-native-firebase/app": {
      platforms: { android: null },
    },
    "@react-native-firebase/messaging": {
      platforms: { android: null },
    },
    "react-native-maps": {
      platforms: { android: null, ios: null },
    },
  },
};
