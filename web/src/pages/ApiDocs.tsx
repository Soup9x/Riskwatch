import { useDeferredValue, useMemo, useState, type ReactNode } from "react";
import { Link } from "react-router";
import { useOpenAPI } from "../api/queries";
import { Badge, Card, CopyField, Empty, ErrorText, Input, PageHeader } from "../components/ui";
import {
  groupByTag,
  matchOp,
  nested,
  operations,
  refName,
  resolve,
  typeLabel,
  type Doc,
  type Op,
  type Param,
  type Schema,
} from "../lib/openapi";

const methodTone: Record<string, string> = {
  get: "bg-sky-500/15 text-sky-300",
  post: "bg-emerald-500/15 text-emerald-300",
  put: "bg-amber-500/15 text-amber-300",
  patch: "bg-amber-500/15 text-amber-300",
  delete: "bg-live/15 text-accent-fg",
};

export default function ApiDocsPage() {
  const spec = useOpenAPI();
  const [query, setQuery] = useState("");
  const q = useDeferredValue(query);
  const doc = spec.data;
  const groups = useMemo(() => {
    if (!doc) return [];
    return groupByTag(doc, operations(doc).filter((o) => !q.trim() || matchOp(o, q)));
  }, [doc, q]);
  const base = `${window.location.origin}/api/v1`;

  return (
    <section className="mx-auto max-w-6xl">
      <PageHeader
        title="API"
        subtitle={doc?.info?.summary ?? "The REST API behind this app."}
        actions={
          <>
            <a className="text-sm text-accent-fg hover:underline" href="/api/v1/openapi.yaml" download="riskwatch-openapi.yaml">
              OpenAPI YAML
            </a>
            <a className="text-sm text-accent-fg hover:underline" href="/api/v1/openapi.json" download="riskwatch-openapi.json">
              JSON
            </a>
          </>
        }
      />
      <Card className="mb-6">
        <div className="grid gap-4 md:grid-cols-2">
          <CopyField label="Base URL" value={base} />
          <div className="text-sm text-muted">
            <p className="mb-1 font-medium text-strong">Authentication</p>
            <p>
              Create a key under <Link className="text-accent-fg hover:underline" to="/account">Account → API keys</Link> and send it as{" "}
              <code className="text-fg">Authorization: Bearer rwk_…</code> (or <code className="text-fg">X-Api-Key</code>). A key acts as you:
              viewers can read channels, the guide, sports and search; everything else needs an admin. Errors are{" "}
              <code className="text-fg">{'{"error":{"code","message"}}'}</code>.
            </p>
          </div>
        </div>
        <p className="mt-3 text-xs text-muted">
          Player apps don't use this API: their M3U, XMLTV, Xtream and HDHomeRun URLs are on your Account page.{" "}
          {doc?.info?.version && <>Spec version {doc.info.version}.</>}
        </p>
      </Card>

      {spec.isPending && <p className="text-muted">Loading…</p>}
      <ErrorText error={spec.error} />
      {doc && (
        <div className="grid gap-6 lg:grid-cols-[13rem_1fr]">
          <nav className="lg:sticky lg:top-4 lg:self-start">
            <Input placeholder="Filter endpoints…" value={query} onChange={(e) => setQuery(e.target.value)} className="mb-3 w-full" />
            <ul className="space-y-0.5 text-sm">
              {groups.map((g) => (
                <li key={g.tag}>
                  <a href={`#tag-${g.tag}`} className="flex justify-between rounded-md px-2 py-1 text-muted hover:bg-panel-hover hover:text-strong">
                    <span className="capitalize">{g.tag}</span>
                    <span className="text-xs">{g.ops.length}</span>
                  </a>
                </li>
              ))}
            </ul>
          </nav>
          <div className="min-w-0 space-y-8">
            {groups.length === 0 && <Empty>No endpoint matches “{q}”.</Empty>}
            {groups.map((g) => (
              <div key={g.tag} id={`tag-${g.tag}`} className="scroll-mt-4">
                <h2 className="font-display text-lg font-semibold capitalize text-strong">{g.tag}</h2>
                {g.description && <p className="mb-3 mt-1 max-w-3xl text-sm text-muted">{g.description}</p>}
                <div className="space-y-2">
                  {g.ops.map((o) => (
                    <Operation key={o.id} doc={doc} o={o} />
                  ))}
                </div>
              </div>
            ))}
          </div>
        </div>
      )}
    </section>
  );
}

function Operation({ doc, o }: { doc: Doc; o: Op }) {
  const body = o.op.requestBody ? resolve(doc, o.op.requestBody) : undefined;
  const isPublic = Array.isArray(o.op.security) && o.op.security.length === 0;
  return (
    <details id={o.id} className="group scroll-mt-4 rounded-xl border border-border bg-panel open:bg-panel">
      <summary className="flex cursor-pointer list-none flex-wrap items-center gap-3 px-3 py-2 hover:bg-panel-hover">
        <span className={`w-16 rounded-md px-2 py-0.5 text-center font-mono text-[11px] font-bold uppercase ${methodTone[o.method]}`}>
          {o.method}
        </span>
        <code className="font-mono text-sm text-strong">{o.path}</code>
        <span className="ml-auto text-sm text-muted">{o.op.summary}</span>
        {isPublic && <Badge>no auth</Badge>}
      </summary>
      <div className="space-y-4 border-t border-border px-4 py-3 text-sm">
        {o.op.description && <p className="max-w-3xl whitespace-pre-line text-muted">{o.op.description}</p>}
        {o.params.length > 0 && (
          <Section title="Parameters">
            <Params doc={doc} params={o.params} />
          </Section>
        )}
        {body && (
          <Section title={`Request body${body.required ? "" : " (optional)"}`}>
            {Object.entries(body.content ?? {}).map(([type, c]) => (
              <div key={type}>
                <p className="mb-1 font-mono text-xs text-muted">{type}</p>
                <SchemaView doc={doc} schema={c.schema} />
              </div>
            ))}
          </Section>
        )}
        <Section title="Responses">
          <ul className="space-y-2">
            {Object.entries(o.op.responses ?? {}).map(([code, raw]) => {
              const r = resolve(doc, raw);
              const content = Object.entries(r.content ?? {});
              return (
                <li key={code}>
                  <span className={`mr-2 font-mono text-xs font-bold ${code.startsWith("2") ? "text-emerald-300" : "text-accent-fg"}`}>{code}</span>
                  <span className="text-muted">{r.description}</span>
                  {content.map(([type, c]) => (
                    <div key={type} className="mt-1 pl-10">
                      {content.length > 1 && <p className="font-mono text-xs text-muted">{type}</p>}
                      <SchemaView doc={doc} schema={c.schema} />
                    </div>
                  ))}
                </li>
              );
            })}
          </ul>
        </Section>
        <p className="font-mono text-[11px] text-muted">operationId: {o.op.operationId}</p>
      </div>
    </details>
  );
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div>
      <h3 className="mb-1.5 text-xs font-semibold uppercase tracking-wide text-muted">{title}</h3>
      {children}
    </div>
  );
}

function Params({ doc, params }: { doc: Doc; params: Param[] }) {
  return (
    <table className="w-full text-left text-sm">
      <tbody className="divide-y divide-border">
        {params.map((p) => (
          <tr key={`${p.in}:${p.name}`} className="align-top">
            <td className="py-1.5 pr-3 font-mono text-xs text-strong">
              {p.name}
              {p.required && <span className="text-accent-fg">*</span>}
            </td>
            <td className="py-1.5 pr-3 text-xs text-muted">{p.in}</td>
            <td className="py-1.5 pr-3 font-mono text-xs text-fg">{typeLabel(p.schema && resolve(doc, p.schema))}</td>
            <td className="py-1.5 text-muted">{p.description}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

/** SchemaView shows a schema's type and, for objects, its properties; named
 * schemas and nested objects expand on click. */
function SchemaView({ doc, schema, depth = 0 }: { doc: Doc; schema?: Schema; depth?: number }) {
  if (!schema) return <span className="text-xs text-muted">no body</span>;
  const inner = nested(schema);
  if (!inner) return <code className="font-mono text-xs text-fg">{typeLabel(schema)}</code>;
  const s = resolve(doc, inner);
  const name = inner.$ref ? refName(inner.$ref) : undefined;
  const props = Object.entries(s.properties ?? {});
  const fields = (
    <div className="mt-1 border-l border-border pl-3">
      {s.description && depth === 0 && <p className="mb-1 text-xs text-muted">{s.description}</p>}
      {props.length === 0 && <code className="font-mono text-xs text-fg">{typeLabel(s)}</code>}
      <ul className="space-y-1">
        {props.map(([k, v]) => {
          const child = nested(v);
          return (
            <li key={k}>
              <span className="font-mono text-xs text-strong">{k}</span>
              {s.required?.includes(k) && <span className="text-accent-fg">*</span>}
              <code className="ml-2 font-mono text-xs text-fg">{typeLabel(v)}</code>
              {v.description && <span className="ml-2 text-xs text-muted">{v.description}</span>}
              {child && depth < 5 && (
                <details className="ml-1">
                  <summary className="cursor-pointer text-[11px] text-accent-fg">fields</summary>
                  <SchemaView doc={doc} schema={v} depth={depth + 1} />
                </details>
              )}
            </li>
          );
        })}
      </ul>
    </div>
  );
  if (depth > 0) return fields;
  return (
    <details open={!name}>
      <summary className="cursor-pointer font-mono text-xs text-fg">
        {typeLabel(schema)} {name && <span className="text-accent-fg">(show fields)</span>}
      </summary>
      {fields}
    </details>
  );
}
