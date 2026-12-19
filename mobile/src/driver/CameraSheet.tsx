import { type BarcodeScanningResult, CameraView, useCameraPermissions } from "expo-camera";
import { useEffect, useRef, useState } from "react";
import { Modal, StyleSheet, View } from "react-native";
import { type StringKey, t } from "../i18n";
import { Button, s } from "../ui/kit";
import { Text } from "../ui/text";
import { base64Bytes, MAX_PHOTO_BYTES, PHOTO_QUALITIES, smallPictureSize } from "./logic";

type Props =
  | { mode: "qr"; visible: boolean; onClose: () => void; onQR: (data: string) => void }
  | { mode: "photo"; visible: boolean; onClose: () => void; onPhoto: (uri: string) => void };

/**
 * Full-screen camera: scans an ID card's QR (first code read wins) or takes an incident photo small enough for the
 * server (≤ 64 KB, S11) — the smallest picture size ≥ 480 px, then lower JPEG quality until it fits.
 */
export function CameraSheet(props: Props) {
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
        {!perm || undecided ? null : !perm.granted ? (
          <View style={[s.card, st.center]}>
            <Text style={s.line}>{t("crew.cameraDenied")}</Text>
            {perm.canAskAgain ? (
              <Button label="crew.allowCamera" onPress={() => void ask()} />
            ) : null}
          </View>
        ) : (
          <CameraView
            ref={cam}
            style={st.cam}
            facing="back"
            onCameraReady={() => void onReady()}
            pictureSize={props.mode === "photo" ? size : undefined}
            barcodeScannerSettings={props.mode === "qr" ? { barcodeTypes: ["qr"] } : undefined}
            onBarcodeScanned={props.mode === "qr" && props.visible ? onScan : undefined}
          />
        )}
        <View style={st.bar}>
          {props.mode === "qr" ? <Text style={st.hint}>{t("crew.scanHint")}</Text> : null}
          {msg ? <Text style={st.hint}>{t(msg)}</Text> : null}
          {props.mode === "photo" && perm?.granted ? (
            <Button label="incident.capture" busy={busy} onPress={() => void capture()} />
          ) : null}
          <Button kind="soft" label="common.close" onPress={props.onClose} />
        </View>
      </View>
    </Modal>
  );
}

const st = StyleSheet.create({
  page: { flex: 1, backgroundColor: "#000" },
  cam: { flex: 1 },
  center: { margin: 16, marginTop: 80, gap: 12 },
  bar: { padding: 16, gap: 10, backgroundColor: "#0f172a" },
  hint: { color: "#fff", fontSize: 15, textAlign: "center" },
});
