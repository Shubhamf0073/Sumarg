import type { components } from "../api/schema";

type Fields = components["schemas"]["ParentRequestFields"];
type Details = Fields["details"];

export type Draft = {
  direction: "to_school" | "from_school";
  name: string;
  mobile: string;
  relation: NonNullable<Details["relation"]> | null;
  note: string;
  /** stop_change: the stop picked from `/parent/children/{id}/stops`; null = said in the note */
  stopId: number | null;
};

/** Indian mobile without +91 / leading 0, or null if it isn't one. */
function mobile10(raw: string): string | null {
  const digits = raw.replace(/\D/g, "");
  const m = digits.length > 10 ? digits.replace(/^(91|0)/, "") : digits;
  return /^[6-9][0-9]{9}$/.test(m) ? m : null;
}

/**
 * The details a request of this kind sends (docs/04 `POST /parent/requests`), or null while a required field is
 * missing, so the send button stays off. The server checks again.
 */
export function requestDetails(kind: Fields["kind"], d: Draft): Details | null {
  const note = d.note.trim();
  switch (kind) {
    case "stop_change":
      // A stop from the picker, or (none fits) the stop wanted said in the note.
      if (d.stopId !== null)
        return { direction: d.direction, stop_id: d.stopId, ...(note ? { note } : {}) };
      return note ? { direction: d.direction, note } : null;
    case "pickup_person": {
      const m = mobile10(d.mobile);
      const name = d.name.trim();
      if (!name || !m || !d.relation) return null;
      return { name, mobile: m, relation: d.relation, ...(note ? { note } : {}) };
    }
    case "contact": {
      if (!note) return null;
      if (!d.mobile.trim()) return { note };
      const m = mobile10(d.mobile);
      return m ? { mobile: m, note } : null;
    }
    case "other":
      return note ? { note } : null;
  }
}
