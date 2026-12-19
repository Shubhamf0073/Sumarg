import { router } from "expo-router";
import { useHome } from "../../src/api/parent";
import { Card, Empty, H, Page } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";

/** My children (from home's list, no extra call); a tap opens the child's card. */
export default function Children() {
  const q = useHome();
  const children = q.data?.children ?? [];
  return (
    <Page q={q} hasData={Boolean(q.data)}>
      {children.length === 0 ? <Empty text="home.noChildren" /> : null}
      {children.map((c) => (
        <Card
          key={c.id}
          onPress={() =>
            router.push({ pathname: "/(parent)/child/[id]", params: { id: String(c.id) } })
          }
        >
          <H>{c.name}</H>
          <Text style={{ color: "#475569" }}>
            {c.class_name} {c.section}
          </Text>
        </Card>
      ))}
    </Page>
  );
}
