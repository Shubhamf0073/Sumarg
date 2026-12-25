import { CalendarDays } from "lucide-react";
import { useState } from "react";
import { useMe } from "../api/auth";
import { useAddHoliday, useCalendar, useRemoveHoliday, useSetSchoolDays } from "../api/calendar";
import { can } from "../lib/perms";
import { Field } from "../shell/field";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";

const DAYS = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"];

/** Today in India, as YYYY-MM-DD (the API checks the range again). */
function istToday(): string {
  return new Intl.DateTimeFormat("en-CA", { timeZone: "Asia/Kolkata" }).format(new Date());
}

function showDate(d: string): string {
  return new Date(`${d}T00:00:00Z`).toLocaleDateString("en-IN", {
    weekday: "short",
    day: "numeric",
    month: "short",
    year: "numeric",
    timeZone: "UTC",
  });
}

/**
 * `/settings/calendar`: the weekdays the buses run and the school's holidays (docs/05 §1). Trips for a day are
 * made at 00:30; a holiday for today cancels today's trips that haven't started. Only an all-campus owner/admin
 * changes it.
 */
export function CalendarPage() {
  const me = useMe();
  const cal = useCalendar();
  const perms = new Set(me.data?.permissions ?? []);
  const canEdit = can(perms, "settings") && me.data?.user?.campus_id == null && !me.data?.read_only;

  return (
    <>
      <PageHeader
        title="School calendar"
        subtitle="Configure active school days and upcoming holidays for automatic trip scheduling."
      />
      {cal.error && <ErrorBanner message={cal.error.message} />}
      {cal.isPending && !cal.data && (
        <section className="card">
          <LoadingTable rows={4} cols={3} />
        </section>
      )}
      {cal.data && (
        <>
          <SchoolDays days={cal.data.school_days ?? []} canEdit={canEdit} />
          <Holidays holidays={cal.data.holidays ?? []} canEdit={canEdit} />
        </>
      )}
    </>
  );
}

function SchoolDays({ days, canEdit }: { days: number[]; canEdit: boolean }) {
  const save = useSetSchoolDays();
  const [sel, setSel] = useState<number[]>(days);
  const changed = sel.join() !== days.join();
  const toggle = (d: number) =>
    setSel((s) => (s.includes(d) ? s.filter((x) => x !== d) : [...s, d].sort((a, b) => a - b)));

  return (
    <section className="card mb16">
      <div className="card-h">
        <span className="card-t">Days the buses run</span>
      </div>
      <div className="card-b" style={{ display: "grid", gap: 10 }}>
        <div className="row" style={{ gap: 14, flexWrap: "wrap" }}>
          {DAYS.map((name, i) => (
            <label key={name} className="chkrow">
              <input
                type="checkbox"
                disabled={!canEdit}
                checked={sel.includes(i + 1)}
                onChange={() => toggle(i + 1)}
              />
              <span>{name}</span>
            </label>
          ))}
        </div>
        <p className="mut fs12">A change applies from tomorrow's trips.</p>
        {save.error && <ErrorBanner message={save.error.message} />}
        {canEdit && (
          <div>
            <button
              className="btn btn-primary"
              type="button"
              disabled={!changed || sel.length === 0 || save.isPending}
              onClick={() => save.mutate(sel)}
            >
              Save days
            </button>
          </div>
        )}
      </div>
    </section>
  );
}

function Holidays({
  holidays,
  canEdit,
}: {
  holidays: { id: number; on_date: string; name: string }[];
  canEdit: boolean;
}) {
  const add = useAddHoliday();
  const remove = useRemoveHoliday();
  const today = istToday();
  const [date, setDate] = useState("");
  const [name, setName] = useState("");
  const [note, setNote] = useState("");
  const [confirmToday, setConfirmToday] = useState(false);

  return (
    <section className="card">
      <div className="card-h">
        <span className="card-t">Holidays</span>
      </div>
      <div className="card-b" style={{ display: "grid", gap: 12 }}>
        {canEdit && (
          <form
            className="inline-form"
            onSubmit={(e) => {
              e.preventDefault();
              if (date === today && !confirmToday) {
                setConfirmToday(true);
                return;
              }
              setConfirmToday(false);
              add.mutate(
                { on_date: date, name },
                {
                  onSuccess: (r) => {
                    setDate("");
                    setName("");
                    setNote(
                      r.trips_cancelled > 0 ? `${r.trips_cancelled} trips today cancelled.` : "",
                    );
                  },
                },
              );
            }}
          >
            <Field label="Date">
              <input
                className="inp"
                type="date"
                required
                min={today}
                value={date}
                onChange={(e) => {
                  setDate(e.target.value);
                  setConfirmToday(false);
                }}
              />
            </Field>
            <div style={{ flex: "1 1 200px", minWidth: 0 }}>
              <Field label="Name">
                <input
                  className="inp"
                  required
                  maxLength={80}
                  placeholder="Diwali"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              </Field>
            </div>
            <button
              className={confirmToday ? "btn btn-danger" : "btn btn-primary"}
              type="submit"
              disabled={add.isPending}
            >
              {confirmToday ? "Cancel today's trips and add" : "Add holiday"}
            </button>
          </form>
        )}
        {confirmToday && (
          <ErrorBanner
            tone="warn"
            message="A holiday today cancels today's trips that haven't started (started ones run on)."
          />
        )}
        {add.error && <ErrorBanner message={add.error.message} />}
        {remove.error && <ErrorBanner message={remove.error.message} />}
        {note && <ErrorBanner tone="ok" message={note} />}
        {holidays.length === 0 ? (
          <EmptyState
            icon={<CalendarDays size={22} />}
            title="No holidays ahead"
            description="Add a holiday date to skip automatic trip scheduling for that day."
          />
        ) : (
          <TableWrap>
            <table className="tbl">
              <thead>
                <tr>
                  <th>Date</th>
                  <th>Name</th>
                  {canEdit && <th />}
                </tr>
              </thead>
              <tbody>
                {holidays.map((h) => (
                  <tr key={h.id}>
                    <td className="b nowrap num">{showDate(h.on_date)}</td>
                    <td>{h.name}</td>
                    {canEdit && (
                      <td style={{ textAlign: "right" }}>
                        <button
                          className="btn btn-sm btn-outline"
                          type="button"
                          disabled={remove.isPending}
                          onClick={() => remove.mutate(h.id)}
                        >
                          Remove
                        </button>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
        <p className="mut fs12">
          Removing a holiday doesn't bring back trips it cancelled. Half-day and activity routes get
          no automatic trips.
        </p>
      </div>
    </section>
  );
}
