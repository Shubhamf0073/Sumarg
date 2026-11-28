import { useState } from "react";
import { useMe } from "../api/auth";
import { useAddHoliday, useCalendar, useRemoveHoliday, useSetSchoolDays } from "../api/calendar";
import { can } from "../lib/perms";
import { Field } from "../shell/field";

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
      <h1 className="fs20 b mb12">School calendar</h1>
      {cal.error && <p role="alert">{cal.error.message}</p>}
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
    <section className="card mb12">
      <div className="card-h">
        <span className="card-t">Days the buses run</span>
      </div>
      <div className="card-b">
        <div className="row" style={{ gap: 12, flexWrap: "wrap" }}>
          {DAYS.map((name, i) => (
            <label key={name} className="row" style={{ gap: 6, alignItems: "center" }}>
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
        <p className="mut fs12 mt8">A change applies from tomorrow's trips.</p>
        {save.error && (
          <p role="alert" className="mt8">
            {save.error.message}
          </p>
        )}
        {canEdit && (
          <button
            className="btn btn-primary mt12"
            type="button"
            disabled={!changed || sel.length === 0 || save.isPending}
            onClick={() => save.mutate(sel)}
          >
            Save days
          </button>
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
      <div className="card-b">
        {canEdit && (
          <form
            className="row mb12"
            style={{ gap: 12, flexWrap: "wrap", alignItems: "flex-end" }}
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
            <button className="btn btn-primary" type="submit" disabled={add.isPending}>
              {confirmToday ? "Cancel today's trips and add" : "Add holiday"}
            </button>
          </form>
        )}
        {confirmToday && (
          <p role="alert" className="mb12">
            A holiday today cancels today's trips that haven't started (started ones run on).
          </p>
        )}
        {add.error && <p role="alert">{add.error.message}</p>}
        {remove.error && <p role="alert">{remove.error.message}</p>}
        {note && <p className="mut">{note}</p>}
        {holidays.length === 0 ? (
          <p className="mut">No holidays ahead.</p>
        ) : (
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
                  <td className="b">{showDate(h.on_date)}</td>
                  <td>{h.name}</td>
                  {canEdit && (
                    <td>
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
        )}
        <p className="mut fs12 mt8">
          Removing a holiday doesn't bring back trips it cancelled. Half-day and activity routes get
          no automatic trips.
        </p>
      </div>
    </section>
  );
}
