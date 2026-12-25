import { ArrowLeft, Check, Cpu, Plus, X } from "lucide-react";
import { type ReactNode, useState } from "react";
import { Link, useParams } from "react-router";
import { useAdminMe } from "../api/admin";
import { useSchools } from "../api/schools";
import {
  type CommandType,
  type Unit,
  type UnitDetail,
  type UnitFilter,
  type UnitStatus,
  useAllocateUnit,
  useInstallUnit,
  useProvisionUnit,
  useReplaceUnit,
  useRetireUnit,
  useReturnUnit,
  useSendCommand,
  useUnit,
  useUnits,
} from "../api/units";
import { formatDate, formatTime } from "../lib/dates";
import { Field } from "../shell/field";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";

const STATUS: Record<UnitStatus, [string, string]> = {
  stock: ["Stock", "bd bd-gray"],
  allocated: ["Allocated", "bd bd-blue"],
  installed: ["Installed", "bd bd-green"],
  repair: ["Repair", "bd bd-orange"],
  retired: ["Retired", "bd bd-red"],
};

const COMMANDS: [CommandType, string][] = [
  ["PING", "Ping"],
  ["REQUEST_STATUS", "Ask for status"],
  ["BUZZER_TEST", "Buzzer test"],
  ["REBOOT", "Reboot"],
];

function when(iso: string | null | undefined): string {
  return iso ? `${formatDate(iso)} ${formatTime(iso)}` : "—";
}

/** Online = the unit is connected (any message counts, M8R.12); only allocated/installed units report. */
function Online({ unit: u }: { unit: Unit }) {
  if (u.status !== "allocated" && u.status !== "installed") return <span className="mut">—</span>;
  return u.health.online ? (
    <span className="bd bd-green">Online</span>
  ) : (
    <span className="bd bd-gray">Offline</span>
  );
}

/** The parts the last status says are not ok (docs/13 §4), or "OK" once it has reported reader health. */
function Problems({ unit: u }: { unit: Unit }) {
  const p = u.health.problems ?? [];
  if (p.length > 0) return <span className="bd bd-orange">{p.join(", ")}</span>;
  return u.health.reader_ok === null ? <span className="mut">—</span> : <span>OK</span>;
}

function okText(v: boolean | null): string {
  if (v === null) return "—";
  return v ? "OK" : "Not OK";
}

/** Rev R antennas D, C1, C2, C3 from status.rdr.ant ("1101" → pill badges with Lucide Check/X). */
function Antennas({ ant }: { ant: string | null }) {
  if (!ant) return <span className="mut">—</span>;
  const names = ["D", "C1", "C2", "C3"];
  return (
    <div className="row" style={{ gap: 6, flexWrap: "wrap" }}>
      {[...ant].map((c, i) => {
        const ok = c === "1";
        const label = names[i] ?? String(i + 1);
        return (
          <span key={label} className={ok ? "bd bd-green" : "bd bd-red"}>
            {label}
            {ok ? <Check size={12} aria-hidden="true" /> : <X size={12} aria-hidden="true" />}
          </span>
        );
      })}
    </div>
  );
}

/** Who may do what (docs/04 "Admin" units); a UI hint, the API enforces. */
function useRole() {
  const me = useAdminMe();
  const role = me.data?.role;
  const sup = role === "superadmin";
  return {
    install: sup || role === "installer",
    command: sup || role === "installer" || role === "support",
    superadmin: sup,
  };
}

/** `/admin/units`: every unit with its school and bus; register new ones from the provisioning station. */
export function UnitsList() {
  const can = useRole();
  const [filter, setFilter] = useState<UnitFilter>({ status: "", q: "" });
  const [adding, setAdding] = useState(false);
  const list = useUnits(filter);
  const rows = list.data?.pages.flatMap((p) => p.items ?? []) ?? [];
  return (
    <>
      <PageHeader
        title="Units"
        subtitle="Provisioned hardware units, fleet assignments and live status health."
        actions={
          can.install &&
          !adding && (
            <button className="btn btn-primary" type="button" onClick={() => setAdding(true)}>
              <Plus size={16} aria-hidden="true" />
              Register unit
            </button>
          )
        }
      />
      {adding && <ProvisionForm onDone={() => setAdding(false)} />}
      <div className="filter-bar">
        <div className="filter-bar-search">
          <input
            className="inp"
            placeholder="Search uid, IMEI or ICCID"
            aria-label="Search uid, IMEI or ICCID"
            maxLength={22}
            value={filter.q}
            onChange={(e) => setFilter({ ...filter, q: e.target.value.trim().toUpperCase() })}
          />
        </div>
        <select
          className="sel"
          aria-label="Status filter"
          style={{ width: "auto", minWidth: 150 }}
          value={filter.status}
          onChange={(e) => setFilter({ ...filter, status: e.target.value as UnitFilter["status"] })}
        >
          <option value="">All statuses</option>
          {(Object.keys(STATUS) as UnitStatus[]).map((s) => (
            <option key={s} value={s}>
              {STATUS[s][0]}
            </option>
          ))}
        </select>
      </div>
      {list.error && <ErrorBanner message={list.error.message} />}
      <section className="card">
        {list.isPending && !list.data ? (
          <LoadingTable rows={5} cols={8} />
        ) : list.data && rows.length === 0 ? (
          <EmptyState
            icon={<Cpu size={22} />}
            title="No units here"
            description="Register a unit from the provisioning station or adjust your filters."
          />
        ) : (
          <TableWrap>
            <table className="tbl">
              <thead>
                <tr>
                  <th>Unit</th>
                  <th>Status</th>
                  <th>School</th>
                  <th>Bus</th>
                  <th>Firmware</th>
                  <th>Online</th>
                  <th>Health</th>
                  <th>Last seen</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((u) => (
                  <tr key={u.id}>
                    <td>
                      <Link className="link m5 b" to={`/admin/units/${u.id}`}>
                        {u.uid}
                      </Link>
                      <div className="fs12 mut">hw {u.hw_rev}</div>
                    </td>
                    <td>
                      <span className={STATUS[u.status][1]}>{STATUS[u.status][0]}</span>
                    </td>
                    <td>{u.school?.label ?? "—"}</td>
                    <td>{u.bus?.label ?? "—"}</td>
                    <td className="nowrap">
                      {u.fw_version ?? "—"} <span className="mut fs12">{u.fw_channel}</span>
                    </td>
                    <td>
                      <Online unit={u} />
                    </td>
                    <td>
                      <Problems unit={u} />
                    </td>
                    <td className="nowrap num">{when(u.last_seen_at)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
        {list.hasNextPage && (
          <div className="card-b" style={{ borderTop: "1px solid var(--line)" }}>
            <button
              className="btn btn-outline"
              type="button"
              disabled={list.isFetchingNextPage}
              onClick={() => void list.fetchNextPage()}
            >
              Load more
            </button>
          </div>
        )}
      </section>
    </>
  );
}

/** The station's registration (docs/12 §9): the secret is typed once and stored only as a hash. */
function ProvisionForm({ onDone }: { onDone: () => void }) {
  const save = useProvisionUnit();
  const [f, setF] = useState({ uid: "", hw_rev: "R", imei: "", iccid: "", secret: "" });
  return (
    <section className="card mb16">
      <div className="card-h">
        <span className="card-t">Register unit</span>
      </div>
      <form
        className="card-b"
        style={{ display: "grid", gap: 14 }}
        onSubmit={(e) => {
          e.preventDefault();
          save.mutate(
            {
              uid: f.uid,
              hw_rev: f.hw_rev,
              secret: f.secret,
              ...(f.imei ? { imei: f.imei } : {}),
              ...(f.iccid ? { iccid: f.iccid } : {}),
            },
            { onSuccess: onDone },
          );
        }}
      >
        <div className="form-grid">
          <Field label="Unit id">
            <input
              className="inp m5"
              required
              pattern="SB-[0-9A-F]{6}"
              placeholder="SB-1A2B3C"
              value={f.uid}
              onChange={(e) => setF({ ...f, uid: e.target.value.trim().toUpperCase() })}
            />
          </Field>
          <Field label="Hardware rev">
            <input
              className="inp"
              required
              pattern="[A-Z0-9]{1,4}"
              value={f.hw_rev}
              onChange={(e) => setF({ ...f, hw_rev: e.target.value.trim().toUpperCase() })}
            />
          </Field>
          <Field label="IMEI">
            <input
              className="inp num"
              inputMode="numeric"
              pattern="[0-9]{15}"
              value={f.imei}
              onChange={(e) => setF({ ...f, imei: e.target.value.trim() })}
            />
          </Field>
          <Field label="SIM ICCID">
            <input
              className="inp num"
              inputMode="numeric"
              pattern="[0-9]{18,22}"
              value={f.iccid}
              onChange={(e) => setF({ ...f, iccid: e.target.value.trim() })}
            />
          </Field>
          <Field label="Secret from the station">
            <input
              className="inp"
              type="password"
              autoComplete="off"
              required
              pattern="[A-Za-z0-9_\-]{32}"
              value={f.secret}
              onChange={(e) => setF({ ...f, secret: e.target.value.trim() })}
            />
          </Field>
        </div>
        {save.error && <ErrorBanner message={save.error.message} />}
        <div className="row" style={{ gap: 8 }}>
          <button className="btn btn-primary" type="submit" disabled={save.isPending}>
            Register
          </button>
          <button className="btn btn-outline" type="button" onClick={onDone}>
            Cancel
          </button>
        </div>
      </form>
    </section>
  );
}

/** `/admin/units/:id`: the unit, the moves its status allows, commands and history (docs/05 §13). */
export function UnitPage() {
  const id = Number(useParams().id);
  const unit = useUnit(id);
  const u = unit.data;
  return (
    <>
      <PageHeader
        title={u ? <span className="m5">{u.uid}</span> : "Unit"}
        subtitle={
          u && (
            <span className="row" style={{ gap: 8, flexWrap: "wrap", marginTop: 4 }}>
              <span className={STATUS[u.status][1]}>{STATUS[u.status][0]}</span>
              <Online unit={u} />
            </span>
          )
        }
        back={
          <Link className="page-back" to="/admin/units">
            <ArrowLeft size={14} aria-hidden="true" />
            Units
          </Link>
        }
      />
      {unit.error && <ErrorBanner message={unit.error.message} />}
      {unit.isPending && !u && (
        <section className="card">
          <LoadingTable rows={4} cols={4} />
        </section>
      )}
      {u && (
        <>
          <section className="card mb12">
            <div className="card-b info-grid">
              <Info label="School">{u.school?.label ?? "—"}</Info>
              <Info label="Bus">{u.bus?.label ?? "—"}</Info>
              <Info label="Hardware">{u.hw_rev}</Info>
              <Info label="Firmware">
                {u.fw_version ?? "—"} ({u.fw_channel})
              </Info>
              <Info label="IMEI">
                <span className="m5">{u.imei ?? "—"}</span>
              </Info>
              <Info label="SIM ICCID">
                <span className="m5">{u.iccid ?? "—"}</span>
              </Info>
              <Info label="Last seen">
                <span className="num">{when(u.last_seen_at)}</span>
              </Info>
              <Info label="Installed">
                <span className="num">{when(u.installed_at)}</span>
              </Info>
            </div>
          </section>
          <section className="card mb12">
            <div className="card-h">
              <span className="card-t">Health as of the last status</span>
              <span className="mut fs12 num">
                kept while offline · last seen {when(u.last_seen_at)}
              </span>
            </div>
            <div className="card-b info-grid">
              <Info label="Problems">
                <Problems unit={u} />
              </Info>
              <Info label="Reader">{okText(u.health.reader_ok)}</Info>
              <Info label="Antennas">
                <Antennas ant={u.health.antennas} />
              </Info>
              <Info label="4G modem">
                {okText(u.health.modem_ok)}
                {u.health.modem_resets !== null && (
                  <span className="mut fs12 num"> · {u.health.modem_resets} resets since boot</span>
                )}
              </Info>
              <Info label="Signal">
                <span className="num">
                  {u.health.csq === null ? "—" : `CSQ ${u.health.csq}`} {u.health.rat ?? ""}
                </span>
              </Info>
              {u.health.camera_ok !== null && (
                <Info label="Camera">{okText(u.health.camera_ok)}</Info>
              )}
            </div>
          </section>
          <Actions unit={u} />
          <Commands unit={u} />
          <History unit={u} />
        </>
      )}
    </>
  );
}

function Info({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div>
      <div className="info-label">{label}</div>
      <div className="fs13">{children}</div>
    </div>
  );
}

function Actions({ unit: u }: { unit: UnitDetail }) {
  const can = useRole();
  const schools = useSchools();
  const allocate = useAllocateUnit(u.id);
  const install = useInstallUnit(u.id);
  const replace = useReplaceUnit(u.id);
  const ret = useReturnUnit(u.id);
  const retire = useRetireUnit(u.id);
  const [pick, setPick] = useState(0);
  const [secret, setSecret] = useState("");
  const [reason, setReason] = useState("");
  const error = [allocate, install, replace, ret, retire].find((m) => m.error)?.error;
  if (!can.install && !can.superadmin) return null;
  if (u.status === "retired") return null;
  return (
    <section className="card mb12">
      <div className="card-h">
        <span className="card-t">Lifecycle actions</span>
      </div>
      <div className="card-b" style={{ display: "grid", gap: 14 }}>
        {can.install && u.status === "stock" && (
          <ActionRow
            label="Allocate to school"
            onGo={() => allocate.mutate(pick)}
            busy={allocate.isPending}
            go="Allocate"
          >
            <select className="sel" value={pick} onChange={(e) => setPick(Number(e.target.value))}>
              <option value={0}>Choose a school</option>
              {(schools.data ?? [])
                .filter((s) => s.status !== "cancelled")
                .map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.display_name} ({s.code})
                  </option>
                ))}
            </select>
          </ActionRow>
        )}
        {can.install && u.status === "allocated" && (
          <ActionRow
            label="Install on bus"
            onGo={() => install.mutate(pick)}
            busy={install.isPending}
            go="Install"
          >
            <select className="sel" value={pick} onChange={(e) => setPick(Number(e.target.value))}>
              <option value={0}>Choose a bus</option>
              {(u.school_buses ?? []).map((b) => (
                <option key={b.id} value={b.id} disabled={b.installed_uid != null}>
                  {b.label}
                  {b.installed_uid ? ` (has ${b.installed_uid})` : ""}
                </option>
              ))}
            </select>
          </ActionRow>
        )}
        {can.install && u.status === "installed" && (
          <ActionRow
            label="Replace with spare (this unit goes to repair; a running trip ends)"
            onGo={() => replace.mutate(pick)}
            busy={replace.isPending}
            go="Replace"
          >
            <select className="sel" value={pick} onChange={(e) => setPick(Number(e.target.value))}>
              <option value={0}>Choose a spare of this school</option>
              {(u.spare_units ?? []).map((s) => (
                <option key={s.id} value={s.id}>
                  {s.label}
                </option>
              ))}
            </select>
          </ActionRow>
        )}
        {can.install && (u.status === "allocated" || u.status === "repair") && (
          <ActionRow
            label="Return to stock (re-provisioned)"
            onGo={() => ret.mutate(secret)}
            busy={ret.isPending}
            go="Return"
          >
            <input
              className="inp"
              type="password"
              autoComplete="off"
              placeholder="New secret from the station"
              pattern="[A-Za-z0-9_\-]{32}"
              value={secret}
              onChange={(e) => setSecret(e.target.value.trim())}
            />
          </ActionRow>
        )}
        {can.superadmin && (
          <ActionRow
            label="Retire (final: the unit can't connect again)"
            onGo={() => retire.mutate(reason)}
            busy={retire.isPending || reason.trim() === ""}
            go="Retire"
            danger
          >
            <input
              className="inp"
              maxLength={200}
              placeholder="Reason, e.g. stolen"
              value={reason}
              onChange={(e) => setReason(e.target.value)}
            />
          </ActionRow>
        )}
        {error && <ErrorBanner message={error.message} />}
      </div>
    </section>
  );
}

function ActionRow(props: {
  label: string;
  go: string;
  busy: boolean;
  danger?: boolean;
  onGo: () => void;
  children: ReactNode;
}) {
  return (
    <form
      className="inline-form"
      onSubmit={(e) => {
        e.preventDefault();
        props.onGo();
      }}
    >
      <div style={{ flex: "1 1 240px", minWidth: 0 }}>
        <Field label={props.label}>{props.children}</Field>
      </div>
      <button
        className={props.danger ? "btn btn-danger" : "btn btn-primary"}
        type="submit"
        disabled={props.busy}
      >
        {props.go}
      </button>
    </form>
  );
}

function Commands({ unit: u }: { unit: UnitDetail }) {
  const can = useRole();
  const send = useSendCommand(u.id);
  const [armed, setArmed] = useState(false);
  return (
    <section className="card mb12">
      <div className="card-h">
        <span className="card-t">Commands</span>
      </div>
      {can.command && u.status !== "retired" && (
        <div
          className="card-b row"
          style={{ gap: 8, flexWrap: "wrap", borderBottom: "1px solid var(--line)" }}
        >
          {COMMANDS.map(([type, label]) => (
            <button
              key={type}
              className="btn btn-sm btn-outline"
              type="button"
              disabled={send.isPending}
              onClick={() => send.mutate({ type })}
            >
              {label}
            </button>
          ))}
          {can.superadmin && (
            <button
              className={armed ? "btn btn-sm btn-danger" : "btn btn-sm btn-outline"}
              type="button"
              disabled={send.isPending}
              onClick={() => {
                if (!armed) {
                  setArmed(true);
                  return;
                }
                setArmed(false);
                send.mutate({ type: "FACTORY_RESET", confirm: true });
              }}
            >
              {armed ? "Confirm factory reset (wipes the journal)" : "Factory reset"}
            </button>
          )}
          <span className="fs12 mut">Sent while the unit is online; dropped after 24 h.</span>
          {send.error && (
            <div style={{ flexBasis: "100%" }}>
              <ErrorBanner message={send.error.message} />
            </div>
          )}
        </div>
      )}
      <TableWrap>
        <table className="tbl">
          <thead>
            <tr>
              <th>Queued</th>
              <th>Command</th>
              <th>Status</th>
              <th>Acked</th>
            </tr>
          </thead>
          <tbody>
            {(u.commands ?? []).length === 0 && (
              <tr>
                <td colSpan={4} className="mut">
                  No commands yet.
                </td>
              </tr>
            )}
            {(u.commands ?? []).map((c) => (
              <tr key={c.id}>
                <td className="nowrap num">{when(c.created_at)}</td>
                <td className="m5">{c.type}</td>
                <td>{c.status}</td>
                <td className="nowrap num">{when(c.acked_at)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </section>
  );
}

function History({ unit: u }: { unit: UnitDetail }) {
  return (
    <section className="card">
      <div className="card-h">
        <span className="card-t">History</span>
      </div>
      <TableWrap>
        <table className="tbl">
          <thead>
            <tr>
              <th>When</th>
              <th>By</th>
              <th>What</th>
            </tr>
          </thead>
          <tbody>
            {(u.history ?? []).map((h) => (
              <tr key={`${h.at}${h.action}`}>
                <td className="nowrap num">{when(h.at)}</td>
                <td>{h.actor}</td>
                <td>{h.summary}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </section>
  );
}
