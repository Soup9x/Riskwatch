import { useState, type FormEvent } from "react";
import {
  type DestinationScope,
  useDeleteNotificationDestination,
  useNotificationDestinations,
  useNotificationTopics,
  useSaveNotificationDestination,
  useTestNotificationDestination,
} from "../api/queries";
import type {
  NotificationDestination,
  NotificationDestinationInput,
  NotificationKind,
  NotificationTopic,
} from "../api/types";
import {
  Badge,
  Button,
  Checkbox,
  Modal,
  Empty,
  ErrorText,
  Field,
  Input,
  PageHeader,
  Select,
} from "../components/ui";
import { PushThisDevice } from "../components/Push";
import { defaultTopicKeys, groupTopics, topicSummary } from "../lib/notify";
import { formatDateTime, relativeTime } from "../lib/time";

const kindLabel: Record<NotificationKind, string> = {
  discord: "Discord",
  ntfy: "ntfy",
  gotify: "Gotify",
  webhook: "Webhook",
  webpush: "Push",
};

export default function NotificationsPage() {
  const dests = useNotificationDestinations();
  const topics = useNotificationTopics();
  const [editing, setEditing] = useState<
    NotificationDestination | "new" | null
  >(null);

  return (
    <section>
      <PageHeader
        title="Notifications"
        subtitle="Send admin alerts to Discord, ntfy, Gotify or any webhook. Each destination picks its topics; repeats are sent once per dedup window and bursts are rate limited and summarised. A destination with the Game reminders topic is offered to users on My teams, and gets only the reminders of users who choose it."
        actions={
          <>
            {topics.data && (
              <PushThisDevice
                scope="shared"
                topics={defaultTopicKeys(topics.data)}
              />
            )}
            <Button
              variant="primary"
              onClick={() => setEditing("new")}
              disabled={!topics.data}
            >
              + Add destination
            </Button>
          </>
        }
      />
      <ErrorText error={dests.error ?? topics.error} />
      {dests.data?.length === 0 && (
        <Empty>
          No destinations yet. Add a Discord webhook to get stream and sync
          alerts.
        </Empty>
      )}
      <div className="grid gap-3">
        {dests.data?.map((d) => (
          <DestinationRow
            key={d.id}
            d={d}
            topics={topics.data ?? []}
            onEdit={() => setEditing(d)}
          />
        ))}
      </div>
      {editing && topics.data && (
        <DestinationForm
          dest={editing === "new" ? null : editing}
          topics={topics.data}
          onClose={() => setEditing(null)}
        />
      )}
    </section>
  );
}

function statusBadge(d: NotificationDestination) {
  if (!d.enabled) return <Badge>Disabled</Badge>;
  const errAt = d.last_error_at ? Date.parse(d.last_error_at) : 0;
  const okAt = d.last_sent_at ? Date.parse(d.last_sent_at) : 0;
  if (d.last_error && errAt >= okAt) return <Badge tone="bad">Failing</Badge>;
  if (!d.last_sent_at) return <Badge>Nothing sent yet</Badge>;
  return <Badge tone="ok">OK</Badge>;
}

export function DestinationRow({
  d,
  topics,
  onEdit,
  scope = "shared",
}: {
  d: NotificationDestination;
  topics: NotificationTopic[];
  onEdit: () => void;
  scope?: DestinationScope;
}) {
  const test = useTestNotificationDestination(scope);
  const [notice, setNotice] = useState("");
  return (
    <div className="rounded-2xl border border-border bg-panel px-4 py-3">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <div className="min-w-48 flex-1">
          <div className="flex items-center gap-2">
            <span className="font-semibold">{d.name}</span>
            {statusBadge(d)}
            <Badge>{kindLabel[d.kind]}</Badge>
          </div>
          <div className="mt-0.5 text-xs text-muted">
            {d.target || "—"} ·{" "}
            {scope === "mine"
              ? "Game reminders"
              : topicSummary(d.topics, topics)}
          </div>
        </div>
        <div className="min-w-24">
          <div className="text-[11px] uppercase tracking-wide text-muted">
            Last sent
          </div>
          <div className="text-sm" title={formatDateTime(d.last_sent_at)}>
            {relativeTime(d.last_sent_at)}
          </div>
        </div>
        <div className="flex items-center gap-1.5">
          <Button
            onClick={() =>
              test.mutate(d.id, {
                onSuccess: () => setNotice("Test notification sent."),
                onError: (err) => setNotice(err.message),
              })
            }
            disabled={test.isPending}
          >
            {test.isPending ? "Sending…" : "Send test"}
          </Button>
          <Button variant="ghost" onClick={onEdit}>
            Edit
          </Button>
        </div>
      </div>
      {d.last_error && (
        <p
          className="mt-2 text-xs text-warn"
          title={formatDateTime(d.last_error_at)}
        >
          {d.last_error} ({relativeTime(d.last_error_at)})
        </p>
      )}
      {notice && <p className="mt-2 text-xs text-muted">{notice}</p>}
    </div>
  );
}

/** DestinationForm adds or edits a destination. With scope "mine" it is the user's own (game reminders only): no topics, dedup or rate settings. */
export function DestinationForm({
  dest,
  topics,
  onClose,
  scope = "shared",
}: {
  dest: NotificationDestination | null;
  topics: NotificationTopic[];
  onClose: () => void;
  scope?: DestinationScope;
}) {
  const personal = scope === "mine";
  const save = useSaveNotificationDestination(scope);
  const del = useDeleteNotificationDestination(scope);
  const isNew = dest === null;
  const [kind, setKind] = useState<NotificationKind>(dest?.kind ?? "discord");
  const [name, setName] = useState(dest?.name ?? "");
  const [url, setUrl] = useState("");
  const [server, setServer] = useState("");
  const [topic, setTopic] = useState("");
  const [token, setToken] = useState("");
  const [secret, setSecret] = useState("");
  const [selected, setSelected] = useState<Set<string>>(
    new Set(dest?.topics ?? defaultTopicKeys(topics)),
  );
  const [dedup, setDedup] = useState(String(dest?.dedup_minutes ?? 10));
  const [rate, setRate] = useState(String(dest?.rate_per_minute ?? 10));
  const [enabled, setEnabled] = useState(dest?.enabled ?? true);
  const [confirmDelete, setConfirmDelete] = useState(false);
  // Changing kind needs every setting for the new kind again.
  const fresh = isNew || kind !== dest.kind;
  const keep = fresh ? "" : " Leave blank to keep the current one.";

  const submit = (e: FormEvent) => {
    e.preventDefault();
    // A user's own destination ignores topics (it carries game reminders only).
    const input: NotificationDestinationInput = {
      name,
      kind,
      enabled,
      topics: personal ? [] : [...selected],
      dedup_minutes: Number(dedup) || 0,
      rate_per_minute: Number(rate) || 1,
    };
    const put = (
      key: "url" | "server" | "topic" | "token" | "secret",
      v: string,
    ) => {
      if (v.trim() || fresh) input[key] = v.trim();
    };
    if (kind === "discord" || kind === "webhook") put("url", url);
    if (kind === "ntfy" || kind === "gotify") put("server", server);
    if (kind === "ntfy") put("topic", topic);
    if (kind === "ntfy" || kind === "gotify") put("token", token);
    if (kind === "webhook") put("secret", secret);
    save.mutate({ id: dest?.id, input }, { onSuccess: onClose });
  };

  const toggle = (key: string, on: boolean) => {
    const next = new Set(selected);
    if (on) next.add(key);
    else next.delete(key);
    setSelected(next);
  };

  return (
    <Modal
      title={
        isNew
          ? personal
            ? "Add a place for your reminders"
            : "Add notification destination"
          : `Edit ${dest.name}`
      }
      onClose={onClose}
      wide={!personal}
    >
      <form onSubmit={submit} className="flex flex-col gap-4">
        <div className="grid grid-cols-2 gap-3">
          <Field label="Type">
            <Select
              value={kind}
              onChange={(e) => setKind(e.target.value as NotificationKind)}
              disabled={kind === "webpush"}
            >
              {kind === "webpush" && (
                <option value="webpush">Push to a device</option>
              )}
              <option value="discord">Discord webhook</option>
              <option value="ntfy">ntfy</option>
              <option value="gotify">Gotify</option>
              <option value="webhook">Generic webhook (JSON)</option>
            </Select>
          </Field>
          <Field label="Name">
            <Input
              value={name}
              onChange={(e) => setName(e.target.value)}
              required
              maxLength={100}
              placeholder={personal ? "My phone" : "Admin alerts"}
            />
          </Field>
        </div>

        {(kind === "discord" || kind === "webhook") && (
          <Field
            label={kind === "discord" ? "Webhook URL" : "URL"}
            hint={
              (kind === "discord"
                ? "Channel settings → Integrations → Webhooks → Copy Webhook URL. Stored encrypted."
                : "Receives a POST with a JSON body (topic, title, message, level, fields, event). Stored encrypted.") +
              (fresh ? "" : ` Currently ${dest.target}.`) +
              keep
            }
          >
            <Input
              value={url}
              onChange={(e) => setUrl(e.target.value)}
              required={fresh}
              type="url"
              autoComplete="off"
              placeholder={
                kind === "discord"
                  ? "https://discord.com/api/webhooks/…"
                  : "https://…"
              }
            />
          </Field>
        )}
        {(kind === "ntfy" || kind === "gotify") && (
          <Field
            label="Server"
            hint={
              (kind === "ntfy"
                ? "Blank uses https://ntfy.sh."
                : "Your Gotify server.") + keep
            }
          >
            <Input
              value={server}
              onChange={(e) => setServer(e.target.value)}
              type="url"
              autoComplete="off"
              required={kind === "gotify" && fresh}
              placeholder={
                kind === "ntfy"
                  ? "https://ntfy.sh"
                  : "https://gotify.example.com"
              }
            />
          </Field>
        )}
        {kind === "ntfy" && (
          <Field
            label="Topic"
            hint={
              "On a public server, anyone who knows the topic can read it: pick something hard to guess." +
              keep
            }
          >
            <Input
              value={topic}
              onChange={(e) => setTopic(e.target.value)}
              required={fresh}
              autoComplete="off"
            />
          </Field>
        )}
        {(kind === "ntfy" || kind === "gotify") && (
          <Field
            label={
              kind === "ntfy" ? "Access token (optional)" : "Application token"
            }
            hint={
              (kind === "gotify" ? "Apps → Create application → token. " : "") +
              "Stored encrypted." +
              (!fresh && dest.has_token
                ? " A token is set; leave blank to keep it."
                : "")
            }
          >
            <Input
              value={token}
              onChange={(e) => setToken(e.target.value)}
              type="password"
              autoComplete="off"
              required={kind === "gotify" && (fresh || !dest.has_token)}
            />
          </Field>
        )}
        {kind === "webhook" && (
          <Field
            label="Signing secret (optional)"
            hint={
              "Bodies are signed as X-Riskwatch-Signature: sha256=<HMAC>." +
              (!fresh && dest.has_secret
                ? " A secret is set; leave blank to keep it."
                : "")
            }
          >
            <Input
              value={secret}
              onChange={(e) => setSecret(e.target.value)}
              type="password"
              autoComplete="off"
            />
          </Field>
        )}

        {!personal && (
          <div>
            <div className="mb-1 text-sm font-medium">Send these</div>
            <div className="grid gap-3 sm:grid-cols-2">
              {groupTopics(topics).map((g) => (
                <fieldset
                  key={g.group}
                  className="rounded-md border border-border px-3 py-2"
                >
                  <legend className="px-1 text-[11px] uppercase tracking-wide text-muted">
                    {g.group}
                  </legend>
                  <div className="flex flex-col gap-1">
                    {g.topics.map((t) => (
                      <Checkbox
                        key={t.key}
                        label={t.label}
                        checked={selected.has(t.key)}
                        onChange={(on) => toggle(t.key, on)}
                      />
                    ))}
                  </div>
                </fieldset>
              ))}
            </div>
          </div>
        )}

        {!personal && (
          <div className="grid grid-cols-2 gap-3">
            <Field
              label="Dedup window (minutes)"
              hint="The same alert (e.g. the same user starting the same channel) is sent once per window. 0 turns it off."
            >
              <Input
                value={dedup}
                onChange={(e) => setDedup(e.target.value)}
                type="number"
                min={0}
                max={1440}
              />
            </Field>
            <Field
              label="Max per minute"
              hint="Extra alerts are counted and summarised in one message."
            >
              <Input
                value={rate}
                onChange={(e) => setRate(e.target.value)}
                type="number"
                min={1}
                max={60}
              />
            </Field>
          </div>
        )}
        <Checkbox label="Enabled" checked={enabled} onChange={setEnabled} />
        <ErrorText error={save.error ?? del.error} />
        <div className="flex items-center justify-between gap-2 pt-2">
          <div>
            {!isNew &&
              (confirmDelete ? (
                <Button
                  variant="danger"
                  onClick={() => del.mutate(dest.id, { onSuccess: onClose })}
                >
                  Delete this destination?
                </Button>
              ) : (
                <Button variant="ghost" onClick={() => setConfirmDelete(true)}>
                  Delete…
                </Button>
              ))}
          </div>
          <div className="flex gap-2">
            <Button onClick={onClose}>Cancel</Button>
            <Button variant="primary" type="submit" disabled={save.isPending}>
              {save.isPending ? "Saving…" : isNew ? "Add destination" : "Save"}
            </Button>
          </div>
        </div>
      </form>
    </Modal>
  );
}
