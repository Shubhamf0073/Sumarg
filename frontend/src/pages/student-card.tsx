import { useState } from "react";
import { useIssueCard, useRevokeCard, useStudent } from "../api/students";
import { formatDate } from "../lib/dates";
import { ErrorBanner } from "../shell/ui";

const LANGUAGE_LABELS: Record<string, string> = {
  en: "English",
  gu: "Gujarati",
  hi: "Hindi",
};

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
    <section className="card mb16">
      <div className="card-h">
        <span className="card-t">Card of {title}</span>
      </div>
      <div className="card-b" style={{ display: "grid", gap: 12 }}>
        {student.error && <ErrorBanner message={student.error.message} />}
        {student.data &&
          (card ? (
            <p className="fs13">
              Current card <span className="b m5">{card.uid}</span>, issued{" "}
              {formatDate(card.issued_at)}.
            </p>
          ) : (
            <p className="mut fs13">No card issued yet.</p>
          ))}
        {student.data && (student.data.app_access || student.data.mobile) && (
          <p className="mut fs12">
            Student app:{" "}
            <span className={`bd ${student.data.app_access ? "bd-teal" : "bd-gray"}`}>
              {student.data.app_access ? "enabled" : "off"}
            </span>
            {student.data.mobile ? ` · ${student.data.mobile}` : ""} ·{" "}
            {LANGUAGE_LABELS[student.data.language] ?? student.data.language}
          </p>
        )}
        {student.data && !active && (
          <ErrorBanner
            tone="info"
            message="This student has left; cards are issued to active students only."
          />
        )}
        {active && (
          <form
            className="inline-form"
            style={{ alignItems: "center" }}
            onSubmit={(e) => {
              e.preventDefault();
              if (normal) issue.mutate(normal, { onSuccess: () => setUid("") });
            }}
          >
            <input
              className="inp m5"
              // biome-ignore lint/a11y/noAutofocus: the desk reader types into the focused box
              autoFocus
              autoComplete="off"
              spellCheck={false}
              maxLength={64}
              aria-label="Card id"
              placeholder="Hold the card on the desk reader, or type its id"
              style={{ width: "100%", maxWidth: 420 }}
              value={uid}
              onChange={(e) => setUid(e.target.value)}
            />
            <button className="btn btn-primary" type="submit" disabled={!normal || issue.isPending}>
              {card ? "Replace card" : "Issue card"}
            </button>
          </form>
        )}
        {uid.trim() !== "" && !normal && (
          <p className="mut fs12">
            24 or 32 hex characters (8, 14 or 20 for an older card). Only digits means the reader
            may be set to decimal: set it to hex.
          </p>
        )}
        {issue.error && <ErrorBanner message={issue.error.message} />}
        {card && !revoking && (
          <div>
            <button className="btn btn-outline" type="button" onClick={() => setRevoking(true)}>
              Revoke card
            </button>
          </div>
        )}
        {card && revoking && (
          <form
            className="inline-form"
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
              style={{ width: "100%", maxWidth: 320 }}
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
        {revoke.error && <ErrorBanner message={revoke.error.message} />}
        <div>
          <button className="btn btn-outline" type="button" onClick={onDone}>
            Close
          </button>
        </div>
      </div>
    </section>
  );
}
