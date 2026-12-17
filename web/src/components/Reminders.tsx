import { useState, type FormEvent } from "react";
import {
  useMySports,
  useNotificationDestinations,
  useOfferedDestinations,
  useUpdateMySports,
} from "../api/queries";
import type { GameReminders, NotificationDestination } from "../api/types";
import { DestinationForm, DestinationRow } from "../pages/Notifications";
import { PushThisDevice } from "./Push";
import {
  browserTimeZone,
  leadChoices,
  reminderSummary,
} from "../lib/reminders";
import {
  Badge,
  Button,
  Card,
  Checkbox,
  ErrorText,
  Field,
  Input,
  Modal,
  Select,
} from "./ui";

/**
 * RemindersCard sets up game reminders: a notification a few minutes before
 * games of followed teams and leagues, sent to the user's own Discord, ntfy,
 * Gotify or webhook destinations, or to shared ones an admin offers.
 */
export function RemindersCard() {
  const mine = useMySports();
  const own = useNotificationDestinations("mine");
  const offered = useOfferedDestinations();
  const update = useUpdateMySports();
  const [settings, setSettings] = useState(false);
  const [editing, setEditing] = useState<
    NotificationDestination | "new" | null
  >(null);
  const r = mine.data?.reminders;
  if (!r) return null;
  const chosen = (offered.data ?? []).filter((o) =>
    r.destinations.includes(o.id),
  );
  const ownEnabled = (own.data ?? []).filter((d) => d.enabled);
  const nowhere = r.enabled && ownEnabled.length === 0 && chosen.length === 0;

  return (
    <Card
      title="Game reminders"
      actions={
        <Button onClick={() => setSettings(true)}>
          {r.enabled ? "Settings" : "Set up"}
        </Button>
      }
    >
      <div className="flex flex-wrap items-center gap-2">
        {r.enabled ? <Badge tone="ok">On</Badge> : <Badge>Off</Badge>}
        <span className="text-sm text-muted">
          {r.enabled
            ? reminderSummary(r)
            : "Get a ping before your teams play, with a link that opens the game in the player."}
        </span>
      </div>
      {nowhere && (
        <p className="mt-2 text-xs text-warn">
          Reminders are on but have nowhere to go. Add a destination below.
        </p>
      )}
      <ErrorText error={own.error ?? offered.error ?? update.error} />

      <div className="mt-4 flex items-center justify-between gap-2">
        <h3 className="text-xs font-semibold uppercase tracking-wide text-muted">
          Send to
        </h3>
        <Button variant="ghost" onClick={() => setEditing("new")}>
          + Add Discord, ntfy or webhook
        </Button>
      </div>
      <div className="mt-2">
        <PushThisDevice scope="mine" />
      </div>
      <div className="mt-2 grid gap-2">
        {own.data?.map((d) => (
          <DestinationRow
            key={d.id}
            d={d}
            topics={[]}
            scope="mine"
            onEdit={() => setEditing(d)}
          />
        ))}
        {chosen.map((o) => (
          <div
            key={o.id}
            className="flex items-center gap-2 rounded-2xl border border-border bg-field px-4 py-2 text-sm"
          >
            <span className="font-medium text-strong">{o.name}</span>
            <Badge>shared</Badge>
          </div>
        ))}
        {own.data?.length === 0 && chosen.length === 0 && (
          <p className="text-sm text-muted">
            Nowhere yet. Add your own Discord webhook or ntfy topic
            {(offered.data?.length ?? 0) > 0
              ? ", or pick a shared one in Settings."
              : "."}
          </p>
        )}
      </div>

      {settings && (
        <ReminderSettingsForm r={r} onClose={() => setSettings(false)} />
      )}
      {editing && (
        <DestinationForm
          dest={editing === "new" ? null : editing}
          topics={[]}
          scope="mine"
          onClose={() => setEditing(null)}
        />
      )}
    </Card>
  );
}

function ReminderSettingsForm({
  r,
  onClose,
}: {
  r: GameReminders;
  onClose: () => void;
}) {
  const update = useUpdateMySports();
  const offered = useOfferedDestinations();
  const [enabled, setEnabled] = useState(r.enabled);
  const [lead, setLead] = useState(r.lead_minutes);
  const [teams, setTeams] = useState(r.teams);
  const [leagues, setLeagues] = useState(r.leagues);
  const [quiet, setQuiet] = useState(r.quiet_start !== "");
  const [quietStart, setQuietStart] = useState(r.quiet_start || "23:00");
  const [quietEnd, setQuietEnd] = useState(r.quiet_end || "07:00");
  const [dests, setDests] = useState(new Set(r.destinations));
  const leads = leadChoices.includes(lead)
    ? leadChoices
    : [...leadChoices, lead].sort((a, b) => a - b);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    update.mutate(
      {
        reminders: {
          enabled,
          lead_minutes: lead,
          teams,
          leagues,
          quiet_start: quiet ? quietStart : "",
          quiet_end: quiet ? quietEnd : "",
          time_zone: browserTimeZone(),
          // Shared ones that are no longer offered drop out.
          destinations: [...dests].filter((id) =>
            offered.data?.some((o) => o.id === id),
          ),
          link_base: window.location.origin,
        },
      },
      { onSuccess: onClose },
    );
  };

  const toggle = (id: number, on: boolean) => {
    const next = new Set(dests);
    if (on) next.add(id);
    else next.delete(id);
    setDests(next);
  };

  return (
    <Modal title="Game reminders" onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <Checkbox
          label="Remind me before games"
          checked={enabled}
          onChange={setEnabled}
        />
        <Field label="How early">
          <Select
            value={lead}
            onChange={(e) => setLead(Number(e.target.value))}
          >
            {leads.map((m) => (
              <option key={m} value={m}>
                {m < 60
                  ? `${m} minutes`
                  : m === 60
                    ? "1 hour"
                    : `${m / 60} hours`}{" "}
                before the start
              </option>
            ))}
          </Select>
        </Field>
        <div className="flex flex-col gap-1.5">
          <div className="text-sm font-medium">Remind me about</div>
          <Checkbox
            label="Games of teams I follow"
            checked={teams}
            onChange={setTeams}
          />
          <Checkbox
            label="Every game or session in leagues and series I follow"
            checked={leagues}
            onChange={setLeagues}
          />
        </div>
        <div className="flex flex-col gap-2">
          <Checkbox
            label="Quiet hours (no reminders)"
            checked={quiet}
            onChange={setQuiet}
          />
          {quiet && (
            <div className="flex items-center gap-2 pl-6 text-sm text-muted">
              from
              <Input
                type="time"
                value={quietStart}
                onChange={(e) => setQuietStart(e.target.value)}
                required
                aria-label="Quiet from"
              />
              to
              <Input
                type="time"
                value={quietEnd}
                onChange={(e) => setQuietEnd(e.target.value)}
                required
                aria-label="Quiet until"
              />
            </div>
          )}
          <p className="text-xs text-muted">
            Times are in your time zone ({browserTimeZone() || "UTC"}).
          </p>
        </div>
        {(offered.data?.length ?? 0) > 0 && (
          <div className="flex flex-col gap-1.5">
            <div className="text-sm font-medium">
              Also send to shared destinations
            </div>
            {offered.data?.map((o) => (
              <Checkbox
                key={o.id}
                label={o.name}
                checked={dests.has(o.id)}
                onChange={(on) => toggle(o.id, on)}
              />
            ))}
          </div>
        )}
        <p className="text-xs text-muted">
          Each game is reminded once, even if its time moves, and never shows a
          score. The link opens the game in the player once its channel is
          ready.
        </p>
        <ErrorText error={update.error} />
        <div className="flex justify-end gap-2 pt-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" disabled={update.isPending}>
            {update.isPending ? "Saving…" : "Save"}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
