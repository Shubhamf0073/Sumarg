import { useState } from "react";
import { useIssueCard, useRevokeCard, useStudent } from "../api/students";
import { formatDate } from "../lib/dates";

/**
 * Same rule as the server (students.NormalizeUID): separators dropped, uppercased; hex of a UHF EPC (96/128 bits, 24/32
 * characters) or of an older 13.56 MHz card's 4/7/10-byte UID (8/14/20).
 */
export function normalizeUID(s: string): string | null {
  const u = s.replace(/[\s:-]/g, "").toUpperCase();
  return /^[0-9A-F]+$/.test(u) && [8, 14, 20, 24, 32].includes(u.length) ? u : null;
}

/**
 * A student's RFID card. The USB UHF desk reader, in keyboard mode, types the card's EPC and Enter into the focused
 * box, which issues the card; or staff type the id printed on it. A new card replaces the current one; the buses carrying the student get it with their next
 * roster (docs/13 §6).
 */
export function StudentCardForm({
  studentId,
  title,
  onDone,
}: {
  studentId: number;
  title: string;
  onDone: () => void;
}) {
  const student = useStudent(studentId);
  const issue = useIssueCard(studentId);
  const revoke = useRevokeCard(studentId);
  const [uid, setUid] = useState("");
  const [reason, setReason] = useState("");
  const [revoking, setRevoking] = useState(false);
  const card = student.data?.card;
  const normal = normalizeUID(uid);
  const active = student.data?.status === "active";

  return (
    <section className="card card-b mb12" style={{ display: "grid", gap: 12 }}>
      <h2 className="fs16 b">Card of {title}</h2>
      {student.error && <p role="alert">{student.error.message}</p>}
      {student.data &&
        (card ? (
          <p>
            Current card{" "}
            <span className="b" style={{ fontFamily: "monospace" }}>
              {card.uid}
            </span>
            , issued {formatDate(card.issued_at)}.
          </p>
        ) : (
          <p className="mut">No card.</p>
        ))}
      {student.data && !active && (
        <p className="mut">This student has left; cards are issued to active students only.</p>
      )}
      {active && (
        <form
          className="row"
          style={{ gap: 8, flexWrap: "wrap", alignItems: "center" }}
          onSubmit={(e) => {
            e.preventDefault();
            if (normal) issue.mutate(normal, { onSuccess: () => setUid("") });
          }}
        >
          <input
            className="inp"
            // biome-ignore lint/a11y/noAutofocus: the desk reader types into the focused box
            autoFocus
            autoComplete="off"
            spellCheck={false}
            maxLength={64}
            aria-label="Card id"
            placeholder="Hold the card on the desk reader, or type its id"
            style={{ minWidth: 320, fontFamily: "monospace" }}
            value={uid}
            onChange={(e) => setUid(e.target.value)}
          />
          <button className="btn btn-primary" type="submit" disabled={!normal || issue.isPending}>
            {card ? "Replace card" : "Issue card"}
          </button>
          {uid.trim() !== "" && !normal && (
            <span className="mut fs12">
              24 or 32 hex characters (8, 14 or 20 for an older card). Only digits means the reader
              may be set to decimal: set it to hex.
            </span>
          )}
        </form>
      )}
      {issue.error && <p role="alert">{issue.error.message}</p>}
      {card && !revoking && (
        <div>
          <button className="btn btn-outline" type="button" onClick={() => setRevoking(true)}>
            Revoke card
          </button>
        </div>
      )}
      {card && revoking && (
        <form
          className="row"
          style={{ gap: 8, flexWrap: "wrap" }}
          onSubmit={(e) => {
            e.preventDefault();
            revoke.mutate(reason.trim(), {
              onSuccess: () => {
                setRevoking(false);
                setReason("");
              },
            });
          }}
        >
          <input
            className="inp"
            maxLength={120}
            aria-label="Reason"
            placeholder="Reason: lost, damaged, returned…"
            value={reason}
            onChange={(e) => setReason(e.target.value)}
          />
          <button
            className="btn btn-danger"
            type="submit"
            disabled={!reason.trim() || revoke.isPending}
          >
            Revoke
          </button>
          <button className="btn btn-outline" type="button" onClick={() => setRevoking(false)}>
            Keep it
          </button>
        </form>
      )}
      {revoke.error && <p role="alert">{revoke.error.message}</p>}
      <div>
        <button className="btn btn-outline" type="button" onClick={onDone}>
          Close
        </button>
      </div>
    </section>
  );
}
