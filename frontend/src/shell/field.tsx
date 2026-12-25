import type { ReactNode } from "react";

/** A labelled form control: the label text above the input passed as children. */
export function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    // biome-ignore lint/a11y/noLabelWithoutControl: the control is passed in as children
    <label className="field">
      <span className="field-label">{label}</span>
      {children}
    </label>
  );
}
