import { router } from "expo-router";
import { View } from "react-native";
import { useRequests } from "../../src/api/parent";
import { t } from "../../src/i18n";
import { istDate } from "../../src/parent/format";
import { Button, Card, Empty, H, Line, Page } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";

const STATUS_TONE = { open: "amber", approved: "green", rejected: "red", closed: "sub" } as const;

/** My children's requests of the last 90 days, whichever guardian sent them; the school answers in the portal. */
export default function Requests() {
  const q = useRequests();
  const items = q.data?.items ?? [];
  return (
    <Page q={q} hasData={Boolean(q.data)}>
      <Button label="requests.new" onPress={() => router.push("/(parent)/request-new")} />
      {items.length === 0 ? <Empty text="requests.empty" /> : null}
      {items.map((r) => (
        <Card key={r.id}>
          <View style={{ flexDirection: "row", justifyContent: "space-between", gap: 8 }}>
            <H>{t(`reqKind.${r.kind}`)}</H>
            <Line tone={STATUS_TONE[r.status]}>{t(`reqStatus.${r.status}`)}</Line>
          </View>
          <Text style={{ color: "#475569", fontSize: 13 }}>
            {r.student_name ?? ""} · {istDate(r.created_at)} · {r.sent_by}
          </Text>
          {typeof r.details.stop_name === "string" ? <Line>{r.details.stop_name}</Line> : null}
          {typeof r.details.name === "string" ? <Line>{r.details.name}</Line> : null}
          {typeof r.details.note === "string" ? <Line tone="sub">{r.details.note}</Line> : null}
          {r.response ? <Line tone="blue">{r.response}</Line> : null}
        </Card>
      ))}
    </Page>
  );
}
