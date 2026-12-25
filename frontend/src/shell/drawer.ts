import { useLayoutEffect, useRef, useState } from "react";
import { useLocation } from "react-router";

const smallScreen = "(max-width: 760px)";

export function navigationSemantics(ariaLabel = "School navigation") {
  return {
    drawer: { role: "dialog", "aria-modal": true, "aria-label": ariaLabel },
    sidebar: { role: "complementary", "aria-label": ariaLabel },
  } as const;
}

/** Accessible responsive navigation drawer shared by the school and Previa Admin shells. */
export function useNavigationDrawer(available: boolean) {
  const { key } = useLocation();
  const [mobile, setMobile] = useState(() => window.matchMedia(smallScreen).matches);
  const [openedAt, setOpenedAt] = useState<string | null>(null);
  const sidebar = useRef<HTMLDivElement>(null);
  const backdrop = useRef<HTMLDivElement>(null);
  const toggle = useRef<HTMLButtonElement>(null);
  const wasOpen = useRef(false);
  const moveToToggle = useRef(false);
  const open = available && mobile && openedAt === key;

  useLayoutEffect(() => {
    const media = window.matchMedia(smallScreen);
    const resize = () => {
      moveToToggle.current = media.matches && !!sidebar.current?.contains(document.activeElement);
      setMobile(media.matches);
      setOpenedAt(null);
    };
    media.addEventListener("change", resize);
    return () => media.removeEventListener("change", resize);
  }, []);

  useLayoutEffect(() => {
    // Clear the previous history entry so Back cannot reopen the drawer.
    if (openedAt !== null && !open) setOpenedAt(null);
    const panel = sidebar.current;
    if (!panel) {
      wasOpen.current = false;
      moveToToggle.current = false;
      return;
    }
    if (!open) {
      if (mobile && (wasOpen.current || moveToToggle.current)) {
        toggle.current?.focus({ preventScroll: true });
      } else if (wasOpen.current) {
        const current = panel.querySelector<HTMLElement>("a.active");
        (current ?? panel.querySelector("a"))?.focus();
      }
      moveToToggle.current = false;
      wasOpen.current = false;
      return;
    }

    wasOpen.current = true;
    panel.querySelector("button")?.focus();
    const shade = backdrop.current;
    const close = () => setOpenedAt(null);
    const onKey = (event: KeyboardEvent) => {
      if (event.defaultPrevented || !panel.isConnected) return;
      // A click on the brand or empty space can leave focus on the page.
      // Leave any separately focused control (such as an SOS action) alone.
      const active = document.activeElement;
      const page = !active || active === document.body || active === document.documentElement;
      if (!page && !panel.contains(active)) return;
      if (event.key === "Escape") {
        event.preventDefault();
        close();
        return;
      }
      if (event.key !== "Tab") return;
      const controls = panel.querySelectorAll<HTMLElement>("button, a[href]");
      const first = controls[0];
      const last = controls[controls.length - 1];
      if (!first || !last) return;
      if (page || active === (event.shiftKey ? first : last)) {
        event.preventDefault();
        (event.shiftKey ? last : first).focus();
      }
    };
    document.addEventListener("keydown", onKey);
    shade?.addEventListener("click", close);
    return () => {
      document.removeEventListener("keydown", onKey);
      shade?.removeEventListener("click", close);
    };
  }, [mobile, open, openedAt]);

  return {
    sidebar,
    backdrop,
    toggle,
    mobile,
    open,
    show: () => setOpenedAt(key),
    close: () => setOpenedAt(null),
  };
}
