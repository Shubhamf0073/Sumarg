import { router } from "expo-router";
import { View } from "react-native";
import { useNotifications } from "../../src/api/parent";
import { deepLink, istDate, istTime } from "../../src/parent/format";
import { Button, Card, Empty, H, Line, Page, s } from "../../src/ui/kit";
import { Text } from "../../src/ui/text";

/** My pushes of the last 30 days, newest first; a tap follows the push's deep link. */
export default function Notifications() {
  const q = useNotifications();
  const items = q.data?.pages.flatMap((p) => p.items ?? []) ?? [];

  return (
    <Page q={q} hasData={Boolean(q.data)}>
      {items.length === 0 ? <Empty text="notif.empty" /> : null}
      {items.map((n) => {
        const link = deepLink(n.data);
        const body = (
          <>
            <View style={{ flexDirection: "row", justifyContent: "space-between", gap: 8 }}>
              <View style={{ flex: 1 }}>
                <H>{n.title}</H>
              </View>
              <Text style={[s.time, { color: "#475569", fontSize: 13 }]}>
                {istDate(n.at)} {istTime(n.at)}
              </Text>
            </View>
            <Line>{n.body}</Line>
          </>
        );
        return (
          <Card
            key={n.id}
            onPress={
              link ? () => router.push(link as Parameters<typeof router.push>[0]) : undefined
            }
          >
            {body}
          </Card>
        );
      })}
      {q.hasNextPage ? (
        <Button
          kind="soft"
          label="notif.more"
          busy={q.isFetchingNextPage}
          onPress={() => void q.fetchNextPage()}
        />
      ) : null}
    </Page>
  );
}
