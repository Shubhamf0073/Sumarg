import { UserMinus } from "lucide-react";
import { useState } from "react";
import { type Absence, useAbsences } from "../api/inbox";
import { formatDate, todayIST } from "../lib/dates";
import { useVocab } from "../lib/vocab";
import { Field } from "../shell/field";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";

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
  const v = useVocab();
  const directionLabel: Record<Absence["direction"], string> = {
    to_school: v.toDest,
    from_school: v.fromDest,
    both: "Both ways",
  };
  const [from, setFrom] = useState(todayIST());
  const [to, setTo] = useState(addDays(todayIST(), 7));
  const list = useAbsences(from, to);
  const rows = list.data ?? [];
  const days = [...new Set(rows.map((a) => a.on_date))];
  return (
    <>
      <PageHeader
        title="Absences"
        subtitle="Students marked by parents as not travelling (read-only)."
      />
      <div className="filter-bar">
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
      {list.error && <ErrorBanner message={list.error.message} />}
      {list.isPending && !list.data && (
        <section className="card">
          <LoadingTable rows={4} cols={6} />
        </section>
      )}
      {list.data && rows.length === 0 && (
        <section className="card card-pad">
          <EmptyState
            icon={<UserMinus size={22} />}
            title="No absences in these days"
            description="Absences marked by parents for this date range will show up here."
          />
        </section>
      )}
      {days.map((day) => {
        const dayRows = rows.filter((a) => a.on_date === day);
        return (
          <section className="card mb12" key={day}>
            <div className="card-h">
              <span className="card-t">
                {formatDate(`${day}T06:30:00Z`)}
                {day === todayIST() && (
                  <span className="bd bd-blue" style={{ marginLeft: 8 }}>
                    Today
                  </span>
                )}
              </span>
              <span className="mut fs12 num">
                {dayRows.length} {dayRows.length === 1 ? "student" : "students"}
              </span>
            </div>
            <TableWrap>
              <table className="tbl">
                <thead>
                  <tr>
                    <th>Student</th>
                    <th>{v.classCol}</th>
                    <th>Not on</th>
                    <th>Routes</th>
                    <th>Reason</th>
                    <th>Marked by</th>
                  </tr>
                </thead>
                <tbody>
                  {dayRows.map((a) => (
                    <tr key={a.id}>
                      <td className="sb6">{a.student.name}</td>
                      <td className="nowrap">
                        {a.student.class_name}
                        {a.student.section && `-${a.student.section}`}
                      </td>
                      <td className="nowrap">{directionLabel[a.direction]}</td>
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
            </TableWrap>
          </section>
        );
      })}
    </>
  );
}
