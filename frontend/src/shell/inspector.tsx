import { X } from "lucide-react";
import { type ReactNode, useCallback, useEffect } from "react";
import { useSearchParams } from "react-router";

export interface InspectorTabDef<T extends string = string> {
  key: T;
  label: string;
  count?: number;
}

/**
 * URL-synced Master-Detail inspector controller (`?inspect=<id>&tab=<key>`, M8R.35).
 * Preserves table filters and scroll position while making inspected rows deep-linkable.
 */
export function useInspector<T extends string>(tabs: readonly [T, ...T[]], defaultTab?: T) {
  const [params, setParams] = useSearchParams();
  const fallbackTab: T = defaultTab ?? tabs[0];
  const rawId = params.get("inspect");
  const parsed = rawId ? Number(rawId) : Number.NaN;
  const inspectId = Number.isInteger(parsed) && parsed > 0 ? parsed : null;

  const rawTab = params.get("tab") as T | null;
  const activeTab: T = rawTab && tabs.includes(rawTab) ? rawTab : fallbackTab;

  const openInspector = useCallback(
    (id: number, tab?: T) => {
      setParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          next.set("inspect", String(id));
          if (tab) next.set("tab", tab);
          else if (!next.get("tab") || !tabs.includes(next.get("tab") as T)) {
            next.set("tab", fallbackTab);
          }
          return next;
        },
        { replace: true },
      );
    },
    [fallbackTab, setParams, tabs],
  );

  const setTab = useCallback(
    (tab: T) => {
      setParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          next.set("tab", tab);
          return next;
        },
        { replace: true },
      );
    },
    [setParams],
  );

  const closeInspector = useCallback(() => {
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        next.delete("inspect");
        next.delete("tab");
        return next;
      },
      { replace: true },
    );
  }, [setParams]);

  useEffect(() => {
    if (inspectId == null) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") closeInspector();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [inspectId, closeInspector]);

  return { inspectId, activeTab, openInspector, setTab, closeInspector };
}

/**
 * Persistent `62% / 38%` Master-Detail split workspace (`>= 1100px`), gracefully converting
 * into a focused right-hand slide-over sheet below `1100px`. Zero nested card-ception.
 */
export function SplitWorkspace<T extends string = string>(props: {
  open: boolean;
  onClose: () => void;
  title?: ReactNode;
  subtitle?: ReactNode;
  badge?: ReactNode;
  headerActions?: ReactNode;
  tabs?: readonly InspectorTabDef<T>[];
  activeTab?: T;
  onTabChange?: (tab: T) => void;
  inspector: ReactNode;
  children: ReactNode;
  ariaLabel?: string;
}) {
  return (
    <div className={props.open ? "split-workspace is-open" : "split-workspace"}>
      <div className="split-master">{props.children}</div>
      {props.open && (
        <>
          <div className="inspector-backdrop" aria-hidden="true" onClick={props.onClose} />
          <aside
            className="inspector-panel"
            aria-label={props.ariaLabel ?? "Detail inspector"}
          >
            <div className="inspector-head">
              <div className="inspector-head-main">
                <div className="inspector-title-row">
                  {props.title && <h2 className="inspector-title">{props.title}</h2>}
                  {props.badge}
                </div>
                {props.subtitle && <div className="inspector-sub">{props.subtitle}</div>}
              </div>
              <div className="inspector-head-actions">
                {props.headerActions}
                <button
                  type="button"
                  className="inspector-close"
                  onClick={props.onClose}
                  aria-label="Close inspector"
                  title="Close (Esc)"
                >
                  <X size={16} aria-hidden="true" />
                </button>
              </div>
            </div>
            {props.tabs && props.tabs.length > 0 && props.onTabChange && (
              <div className="inspector-tabs" role="tablist">
                {props.tabs.map((t) => {
                  const selected = t.key === props.activeTab;
                  return (
                    <button
                      key={t.key}
                      type="button"
                      role="tab"
                      aria-selected={selected}
                      className={selected ? "inspector-tab is-active" : "inspector-tab"}
                      onClick={() => props.onTabChange?.(t.key)}
                    >
                      <span>{t.label}</span>
                      {t.count != null && <span className="inspector-tab-n num">{t.count}</span>}
                    </button>
                  );
                })}
              </div>
            )}
            <div className="inspector-body">{props.inspector}</div>
          </aside>
        </>
      )}
    </div>
  );
}

/** Flat hairline-separated section inside an Inspector drawer (never a nested bordered card). */
export function InspectorSection(props: {
  title?: ReactNode;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="inspector-sec">
      {(props.title || props.action) && (
        <div className="inspector-sec-head">
          {props.title && <h3 className="inspector-sec-title">{props.title}</h3>}
          {props.action}
        </div>
      )}
      {props.children}
    </section>
  );
}

export function InspectorKV(props: {
  items: ReadonlyArray<{ label: string; value: ReactNode; mono?: boolean }>;
}) {
  return (
    <dl className="inspector-kv">
      {props.items.map((item) => (
        <div key={item.label} className="inspector-kv-item">
          <dt className="inspector-kv-dt">{item.label}</dt>
          <dd className={item.mono ? "inspector-kv-dd num" : "inspector-kv-dd"}>{item.value}</dd>
        </div>
      ))}
    </dl>
  );
}
