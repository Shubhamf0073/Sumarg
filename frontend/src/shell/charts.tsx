import type { ReactNode } from "react";
import type { DashboardActivityBucket } from "../api/inbox";

export interface DonutSegment {
  label: string;
  value: number;
  color: string;
}

/**
 * Pure-SVG DonutRing (ADR A41, M8R.35): zero third-party chart libraries,
 * semantic Hallway/Midnight CSS variables, and tabular numerals.
 */
export function DonutRing(props: {
  segments: readonly DonutSegment[];
  total?: number;
  centerValue: string | number;
  centerLabel: string;
  ariaLabel: string;
  size?: number;
  strokeWidth?: number;
}) {
  const size = props.size ?? 116;
  const sw = props.strokeWidth ?? 13;
  const r = (size - sw) / 2;
  const circ = 2 * Math.PI * r;
  const sum = props.segments.reduce((acc, s) => acc + Math.max(0, s.value), 0);
  const denom = Math.max(props.total ?? sum, sum, 1);

  let offset = 0;
  const arcs = props.segments
    .filter((s) => s.value > 0)
    .map((s) => {
      const len = (Math.max(0, s.value) / denom) * circ;
      const dash = `${Math.max(0, len - (sum > s.value ? 1.5 : 0))} ${circ}`;
      const dashOffset = -offset;
      offset += len;
      return { ...s, dash, dashOffset };
    });

  return (
    <div className="donut-wrap">
      <div className="donut-svg-box" style={{ width: size, height: size }}>
        <svg
          width={size}
          height={size}
          viewBox={`0 0 ${size} ${size}`}
          role="img"
          aria-label={props.ariaLabel}
        >
          <circle
            cx={size / 2}
            cy={size / 2}
            r={r}
            fill="none"
            stroke="var(--surface-2)"
            strokeWidth={sw}
          />
          <g transform={`rotate(-90 ${size / 2} ${size / 2})`}>
            {arcs.map((a) => (
              <circle
                key={a.label}
                cx={size / 2}
                cy={size / 2}
                r={r}
                fill="none"
                stroke={a.color}
                strokeWidth={sw}
                strokeDasharray={a.dash}
                strokeDashoffset={a.dashOffset}
                strokeLinecap="butt"
              >
                <title>{`${a.label}: ${a.value}`}</title>
              </circle>
            ))}
          </g>
        </svg>
        <div className="donut-center">
          <span className="donut-val num">{props.centerValue}</span>
          <span className="donut-sub">{props.centerLabel}</span>
        </div>
      </div>
      <ul className="chart-legend">
        {props.segments.map((s) => (
          <li key={s.label} className="chart-legend-row">
            <span className="chart-swatch" style={{ backgroundColor: s.color }} aria-hidden="true" />
            <span className="chart-legend-label">{s.label}</span>
            <span className="chart-legend-val num">{s.value}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

/**
 * Pure-SVG 30-minute IST Boarding & Alighting Activity Bars (ADR A41, M8R.35).
 */
export function ActivityBars(props: {
  buckets: readonly DashboardActivityBucket[];
  ariaLabel?: string;
  emptyHint?: ReactNode;
}) {
  const buckets = props.buckets;
  if (buckets.length === 0) {
    return (
      <div className="chart-empty">
        <span>{props.emptyHint ?? "Boarding activity appears here as trips run today."}</span>
      </div>
    );
  }

  const maxVal = Math.max(
    4,
    ...buckets.map((b) => Math.max(0, b.boards) + Math.max(0, b.alights)),
  );
  const w = 320;
  const h = 116;
  const padTop = 8;
  const padBottom = 22;
  const plotH = h - padTop - padBottom;
  const slotW = w / Math.max(buckets.length, 1);
  const barW = Math.min(24, Math.max(8, slotW * 0.56));

  return (
    <div className="activity-bars-wrap">
      <svg
        className="activity-bars-svg"
        viewBox={`0 0 ${w} ${h}`}
        preserveAspectRatio="none"
        role="img"
        aria-label={props.ariaLabel ?? "Today's 30-minute IST boarding and drop activity"}
      >
        {[0, 0.5, 1].map((f) => {
          const y = padTop + plotH * (1 - f);
          return (
            <line
              key={f}
              x1={0}
              y1={y}
              x2={w}
              y2={y}
              stroke="var(--line)"
              strokeWidth={1}
              strokeDasharray={f === 0 ? undefined : "2 3"}
            />
          );
        })}
        {buckets.map((b, idx) => {
          const boards = Math.max(0, b.boards);
          const alights = Math.max(0, b.alights);
          const bH = (boards / maxVal) * plotH;
          const aH = (alights / maxVal) * plotH;
          const cx = idx * slotW + slotW / 2;
          const x = cx - barW / 2;
          const baseY = padTop + plotH;
          const showTick =
            buckets.length <= 7 || idx === 0 || idx === buckets.length - 1 || idx % 2 === 0;
          return (
            <g key={b.bucket_ist}>
              <title>{`${b.bucket_ist} IST — ${boards} boarded, ${alights} dropped`}</title>
              {boards > 0 && (
                <rect
                  x={x}
                  y={baseY - bH}
                  width={barW}
                  height={Math.max(2, bH)}
                  rx={2}
                  fill="var(--brand)"
                />
              )}
              {alights > 0 && (
                <rect
                  x={x}
                  y={baseY - bH - aH}
                  width={barW}
                  height={Math.max(2, aH)}
                  rx={2}
                  fill="var(--green)"
                />
              )}
              {showTick && (
                <text
                  x={cx}
                  y={h - 6}
                  textAnchor="middle"
                  fontSize="9.5"
                  fill="var(--muted)"
                  style={{ fontVariantNumeric: "tabular-nums" }}
                >
                  {b.bucket_ist}
                </text>
              )}
            </g>
          );
        })}
      </svg>
      <div className="activity-legend">
        <span className="activity-key">
          <span className="chart-swatch" style={{ backgroundColor: "var(--brand)" }} aria-hidden="true" />
          Boarded
        </span>
        <span className="activity-key">
          <span className="chart-swatch" style={{ backgroundColor: "var(--green)" }} aria-hidden="true" />
          Dropped
        </span>
      </div>
    </div>
  );
}
