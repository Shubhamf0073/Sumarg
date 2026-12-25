import { Clock } from "lucide-react";
import { EmptyState } from "../shell/ui";

export function Placeholder({ title }: { title: string }) {
  return (
    <section className="card card-pad">
      <EmptyState
        icon={<Clock size={22} />}
        title={title}
        description="This screen is not available yet."
      />
    </section>
  );
}
