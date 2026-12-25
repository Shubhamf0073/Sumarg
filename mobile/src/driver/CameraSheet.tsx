import Ionicons from "@expo/vector-icons/Ionicons";
import { type BarcodeScanningResult, CameraView, useCameraPermissions } from "expo-camera";
import { useContext, useEffect, useRef, useState } from "react";
import { Modal, StyleSheet, View } from "react-native";
import { SafeAreaInsetsContext } from "react-native-safe-area-context";
import { type StringKey, t } from "../i18n";
import { Button, s } from "../ui/kit";
import { Text } from "../ui/text";
import { useTheme } from "../ui/theme";
import { base64Bytes, MAX_PHOTO_BYTES, PHOTO_QUALITIES, smallPictureSize } from "./logic";

type Props =
  | { mode: "qr"; visible: boolean; onClose: () => void; onQR: (data: string) => void }
  | { mode: "photo"; visible: boolean; onClose: () => void; onPhoto: (uri: string) => void };

/**
 * Full-screen camera: scans an ID card's QR (first code read wins) or takes an incident photo small enough for the
 * server (≤ 64 KB, S11) — the smallest picture size ≥ 480 px, then lower JPEG quality until it fits.
 */
export function CameraSheet(props: Props) {
  const theme = useTheme();
  const insets = useContext(SafeAreaInsetsContext) ?? { top: 0, bottom: 0, left: 0, right: 0 };
  const [perm, ask] = useCameraPermissions();
  const cam = useRef<CameraView>(null);
  const [size, setSize] = useState<string | undefined>();
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<StringKey | null>(null);
  const done = useRef(false);

  // The first open asks Android/iOS for the camera; the "camera is off" card is only for a real refusal (M11.4: it
  // showed before the system prompt had been seen).
  const undecided = perm?.status === "undetermined";
  useEffect(() => {
    if (props.visible && undecided) void ask();
  }, [props.visible, undecided, ask]);

  const onReady = async () => {
    done.current = false;
    if (props.mode !== "photo" || !cam.current) return;
    try {
      setSize(smallPictureSize(await cam.current.getAvailablePictureSizesAsync()));
    } catch {
      setSize(undefined);
    }
  };

  const onScan = (r: BarcodeScanningResult) => {
    if (props.mode !== "qr" || done.current || !r.data) return;
    done.current = true;
    props.onQR(r.data);
  };

  const capture = async () => {
    if (props.mode !== "photo" || !cam.current) return;
    setBusy(true);
    setMsg(null);
    try {
      for (const quality of PHOTO_QUALITIES) {
        const p = await cam.current.takePictureAsync({ quality, base64: true, exif: false });
        if (p?.base64 && base64Bytes(p.base64) <= MAX_PHOTO_BYTES) {
          props.onPhoto(p.uri);
          return;
        }
      }
      setMsg("incident.photoTooBig");
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal visible={props.visible} animationType="slide" onRequestClose={props.onClose}>
      <View style={st.page}>
        {!perm || undecided ? (
          <View style={st.cam} />
        ) : !perm.granted ? (
          <View style={st.deniedWrap}>
            <View
              style={[
                s.card,
                st.center,
                { backgroundColor: theme.surface, borderColor: theme.border },
              ]}
            >
              <View style={[st.deniedIcon, { backgroundColor: theme.amberSoft }]}>
                <Ionicons name="camera-outline" size={28} color={theme.amber} />
              </View>
              <Text style={[s.line, { color: theme.ink, textAlign: "center" }]}>
                {t("crew.cameraDenied")}
              </Text>
              {perm.canAskAgain ? (
                <Button label="crew.allowCamera" onPress={() => void ask()} />
              ) : null}
            </View>
          </View>
        ) : (
          <View style={st.camWrap}>
            <CameraView
              ref={cam}
              style={st.cam}
              facing="back"
              onCameraReady={() => void onReady()}
              pictureSize={props.mode === "photo" ? size : undefined}
              barcodeScannerSettings={props.mode === "qr" ? { barcodeTypes: ["qr"] } : undefined}
              onBarcodeScanned={props.mode === "qr" && props.visible ? onScan : undefined}
            />
            {props.mode === "qr" ? (
              <View pointerEvents="none" style={st.finderOverlay}>
                <View style={st.finder}>
                  <View style={[st.corner, st.tl]} />
                  <View style={[st.corner, st.tr]} />
                  <View style={[st.corner, st.bl]} />
                  <View style={[st.corner, st.br]} />
                </View>
              </View>
            ) : null}
          </View>
        )}
        <View style={[st.bar, { paddingBottom: Math.max(16, insets.bottom + 12) }]}>
          {props.mode === "qr" ? <Text style={st.hint}>{t("crew.scanHint")}</Text> : null}
          {msg ? <Text style={st.hint}>{t(msg)}</Text> : null}
          {props.mode === "photo" && perm?.granted ? (
            <Button
              icon="camera"
              label="incident.capture"
              busy={busy}
              onPress={() => void capture()}
            />
          ) : null}
          <Button kind="soft" label="common.close" onPress={props.onClose} />
        </View>
      </View>
    </Modal>
  );
}

const st = StyleSheet.create({
  page: { flex: 1, backgroundColor: "#000" },
  camWrap: { flex: 1, position: "relative" },
  cam: { flex: 1 },
  finderOverlay: {
    ...StyleSheet.absoluteFillObject,
    alignItems: "center",
    justifyContent: "center",
  },
  finder: { width: 220, height: 220, position: "relative" },
  corner: {
    position: "absolute",
    width: 28,
    height: 28,
    borderColor: "#FFFFFF",
  },
  tl: { top: 0, left: 0, borderTopWidth: 4, borderLeftWidth: 4, borderTopLeftRadius: 8 },
  tr: { top: 0, right: 0, borderTopWidth: 4, borderRightWidth: 4, borderTopRightRadius: 8 },
  bl: { bottom: 0, left: 0, borderBottomWidth: 4, borderLeftWidth: 4, borderBottomLeftRadius: 8 },
  br: {
    bottom: 0,
    right: 0,
    borderBottomWidth: 4,
    borderRightWidth: 4,
    borderBottomRightRadius: 8,
  },
  deniedWrap: { flex: 1, justifyContent: "center", padding: 16 },
  center: { gap: 14, alignItems: "center", padding: 24 },
  deniedIcon: {
    width: 56,
    height: 56,
    borderRadius: 28,
    alignItems: "center",
    justifyContent: "center",
  },
  bar: { padding: 16, gap: 10, backgroundColor: "#07090F" },
  hint: { color: "#FFFFFF", fontSize: 15, textAlign: "center" },
});
