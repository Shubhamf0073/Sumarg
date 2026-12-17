import { useState } from "react";
import { type Absence, useAbsences } from "../api/inbox";
import { formatDate, todayIST } from "../lib/dates";
import { Field } from "../shell/field";

const DIRECTION: Record<Absence["direction"], string> = {
  to_school: "To school",
  from_school: "Home",
  both: "Both ways",
};

function addDays(date: string, n: number): string {
  const d = new Date(`${date}T00:00:00Z`);
  d.setUTCDate(d.getUTCDate() + n);
  return d.toISOString().slice(0, 10);
}

/**
 * `/absences`: children parents marked as not travelling (docs/05 §8), by day, in my scope. Read only: parents mark
 * and cancel them in the app; the driver's list greys them out.
 */
export function AbsencesPage() {
  const [from, setFrom] = useState(todayIST());
  const [to, setTo] = useState(addDays(todayIST(), 7));
  const list = useAbsences(from, to);
  const rows = list.data ?? [];
  const days = [...new Set(rows.map((a) => a.on_date))];
  return (
    <>
      <h1 className="fs20 b mb12">Absences</h1>
      <div className="row mb12" style={{ gap: 12, flexWrap: "wrap", alignItems: "flex-end" }}>
        <Field label="From">
          <input
            className="inp"
            type="date"
            value={from}
            onChange={(e) => e.target.value && setFrom(e.target.value)}
          />
        </Field>
        <Field label="To">
          <input
            className="inp"
            type="date"
            value={to}
            min={from}
            max={addDays(from, 31)}
            onChange={(e) => e.target.value && setTo(e.target.value)}
          />
        </Field>
      </div>
      {list.error && <p role="alert">{list.error.message}</p>}
      {list.data && rows.length === 0 && <p className="mut">No absences in these days.</p>}
      {days.map((day) => (
        <section className="card mb12" key={day}>
          <div className="card-h">
            <span className="card-t">
              {formatDate(`${day}T06:30:00Z`)}
              {day === todayIST() && " · today"}
            </span>
          </div>
          <div className="card-b">
            <table className="tbl">
              <thead>
                <tr>
                  <th>Student</th>
                  <th>Class</th>
                  <th>Not on</th>
                  <th>Routes</th>
                  <th>Reason</th>
                  <th>Marked by</th>
                </tr>
              </thead>
              <tbody>
                {rows
                  .filter((a) => a.on_date === day)
                  .map((a) => (
                    <tr key={a.id}>
                      <td className="b">{a.student.name}</td>
                      <td>
                        {a.student.class_name}
                        {a.student.section && `-${a.student.section}`}
                      </td>
                      <td>{DIRECTION[a.direction]}</td>
                      <td className="mut">
                        {[a.to_route?.label, a.from_route?.label].filter(Boolean).join(" / ") ||
                          "—"}
                      </td>
                      <td>{a.reason || <span className="mut">—</span>}</td>
                      <td>{a.marked_by ?? <span className="mut">—</span>}</td>
                    </tr>
                  ))}
              </tbody>
            </table>
          </div>
        </section>
      ))}
    </>
  );
}
