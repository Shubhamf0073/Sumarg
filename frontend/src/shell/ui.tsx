import { AlertCircle, AlertTriangle, CheckCircle2, Info } from "lucide-react";
import type { ReactNode } from "react";

export function SumargMark({ size = 32 }: { size?: number }) {
  return (
    <span
      className="sumarg-mark"
      style={{ width: size, height: size, borderRadius: Math.round(size * 0.25) }}
      aria-hidden="true"
    >
      <img src="/favicon.svg" alt="" width={size} height={size} />
    </span>
  );
}

export function BrandMark({ size = "sm" }: { size?: "sm" | "lg" }) {
  return <SumargMark size={size === "lg" ? 40 : 32} />;
}

export function PageHeader(props: {
  title: ReactNode;
  subtitle?: ReactNode;
  actions?: ReactNode;
  back?: ReactNode;
}) {
  return (
    <div className="page-head">
      <div className="page-head-main">
        {props.back}
        <h1 className="page-title">{props.title}</h1>
        {props.subtitle && <p className="page-sub">{props.subtitle}</p>}
      </div>
      {props.actions && <div className="page-actions">{props.actions}</div>}
    </div>
  );
}

export function TableWrap({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={className ? `tbl-wrap ${className}` : "tbl-wrap"}>{children}</div>;
}

export function EmptyState(props: {
  icon?: ReactNode;
  title: string;
  description?: string;
  action?: ReactNode;
}) {
  return (
    <div className="empty-state">
      {props.icon && (
        <div className="empty-ic" aria-hidden="true">
          {props.icon}
        </div>
      )}
      <div className="empty-title">{props.title}</div>
      {props.description && <p className="empty-desc">{props.description}</p>}
      {props.action && <div className="mt8">{props.action}</div>}
    </div>
  );
}

export type BannerTone = "error" | "warn" | "info" | "ok";

export function ErrorBanner(props: { message: ReactNode; tone?: BannerTone; className?: string }) {
  const tone = props.tone ?? "error";
  const Icon =
    tone === "error"
      ? AlertCircle
      : tone === "warn"
        ? AlertTriangle
        : tone === "ok"
          ? CheckCircle2
          : Info;
  const role = tone === "error" || tone === "warn" ? "alert" : "status";
  return (
    <div
      role={role}
      className={`alert-box alert-${tone}${props.className ? ` ${props.className}` : ""}`}
    >
      <Icon size={17} aria-hidden="true" />
      <div style={{ minWidth: 0, flex: 1 }}>{props.message}</div>
    </div>
  );
}

export function LoadingCards({ count = 6 }: { count?: number }) {
  return (
    <div className="kpis" role="status" aria-busy="true" aria-label="Loading">
      {Array.from({ length: count }, (_, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: static skeleton placeholders
        <div key={i} className="skeleton-card" />
      ))}
    </div>
  );
}

export function LoadingTable({ rows = 5, cols = 5 }: { rows?: number; cols?: number }) {
  return (
    <div
      className="card-b"
      role="status"
      aria-busy="true"
      aria-label="Loading"
      style={{ display: "grid", gap: 10 }}
    >
      {Array.from({ length: rows }, (_, r) => (
        <div
          // biome-ignore lint/suspicious/noArrayIndexKey: static skeleton placeholders
          key={r}
          style={{ display: "grid", gridTemplateColumns: `repeat(${cols}, 1fr)`, gap: 12 }}
        >
          {Array.from({ length: cols }, (_, c) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: static skeleton placeholders
            <div key={c} className="skeleton-line" style={{ width: c === 0 ? "70%" : "90%" }} />
          ))}
        </div>
      ))}
    </div>
  );
}
