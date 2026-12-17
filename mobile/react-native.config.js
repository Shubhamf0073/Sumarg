// Firebase messaging is linked on iOS only, for the FCM token (M5.3). On Android, expo-notifications already gives an
// FCM token and receives pushes through its own messaging service; a second service would take foreground messages
// away from it.
module.exports = {
  dependencies: {
    "@react-native-firebase/messaging": {
      platforms: { android: null },
    },
  },
};
