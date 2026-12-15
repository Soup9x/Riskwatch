// Helpers for the in-app API docs page: a loose reading of an OpenAPI 3.1
// document (only what the page shows).

export type Schema = {
  $ref?: string;
  type?: string | string[];
  format?: string;
  description?: string;
  properties?: Record<string, Schema>;
  required?: string[];
  items?: Schema;
  enum?: unknown[];
  oneOf?: Schema[];
  anyOf?: Schema[];
  allOf?: Schema[];
  additionalProperties?: boolean | Schema;
  default?: unknown;
  minimum?: number;
  maximum?: number;
};

export type Param = { $ref?: string; name: string; in: string; required?: boolean; description?: string; schema?: Schema };
type Content = Record<string, { schema?: Schema }>;
export type Body = { $ref?: string; description?: string; required?: boolean; content?: Content };
export type Response = { $ref?: string; description?: string; content?: Content };

export type Operation = {
  operationId?: string;
  summary?: string;
  description?: string;
  tags?: string[];
  parameters?: Param[];
  requestBody?: Body;
  responses?: Record<string, Response>;
  security?: unknown[];
};

export type Doc = {
  openapi?: string;
  info?: { title?: string; version?: string; summary?: string; description?: string };
  tags?: { name: string; description?: string }[];
  paths?: Record<string, Record<string, unknown>>;
  components?: {
    schemas?: Record<string, Schema>;
    parameters?: Record<string, Param>;
    responses?: Record<string, Response>;
    requestBodies?: Record<string, Body>;
  };
};

export const METHODS = ["get", "post", "put", "patch", "delete"] as const;
export type Method = (typeof METHODS)[number];

export type Op = { method: Method; path: string; tag: string; id: string; op: Operation; params: Param[] };

/** refName is the last segment of a "#/components/schemas/Name" reference. */
export function refName(ref: string): string {
  return ref.slice(ref.lastIndexOf("/") + 1);
}

/** resolve follows a local $ref (once per hop, at most 8 hops). */
export function resolve<T extends { $ref?: string }>(doc: Doc, x: T): T {
  let cur: T = x;
  for (let i = 0; i < 8 && cur?.$ref; i++) {
    const parts = cur.$ref.replace(/^#\//, "").split("/");
    let v: unknown = doc;
    for (const p of parts) v = (v as Record<string, unknown> | undefined)?.[p];
    if (!v) break;
    cur = v as T;
  }
  return cur;
}

/** operations lists every operation, with path-level parameters merged in. */
export function operations(doc: Doc): Op[] {
  const out: Op[] = [];
  for (const [path, item] of Object.entries(doc.paths ?? {})) {
    const shared = ((item.parameters as Param[] | undefined) ?? []).map((p) => resolve(doc, p));
    for (const method of METHODS) {
      const op = item[method] as Operation | undefined;
      if (!op) continue;
      const own = (op.parameters ?? []).map((p) => resolve(doc, p));
      const params = [...shared.filter((s) => !own.some((o) => o.name === s.name && o.in === s.in)), ...own];
      out.push({ method, path, op, params, tag: op.tags?.[0] ?? "other", id: op.operationId ?? `${method}-${path}` });
    }
  }
  return out;
}

/** matchOp: every word of q must appear in the path, summary, id, tag or description. */
export function matchOp(o: Op, q: string): boolean {
  const hay = [o.method, o.path, o.op.summary, o.op.operationId, o.tag, o.op.description].join(" ").toLowerCase();
  return q
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .every((w) => hay.includes(w));
}

/** groupByTag keeps the document's tag order, then any other tags. */
export function groupByTag(doc: Doc, ops: Op[]): { tag: string; description?: string; ops: Op[] }[] {
  const order = (doc.tags ?? []).map((t) => t.name);
  const tags = [...order, ...ops.map((o) => o.tag).filter((t) => !order.includes(t))];
  const seen = new Set<string>();
  const out: { tag: string; description?: string; ops: Op[] }[] = [];
  for (const tag of tags) {
    if (seen.has(tag)) continue;
    seen.add(tag);
    const list = ops.filter((o) => o.tag === tag);
    if (list.length) out.push({ tag, description: doc.tags?.find((t) => t.name === tag)?.description, ops: list });
  }
  return out;
}

/** typeLabel is a short type description: "Provider", "Channel[]", "string (date-time)", "a | b". */
export function typeLabel(s: Schema | undefined): string {
  if (!s) return "any";
  if (s.$ref) return refName(s.$ref);
  const alts = s.oneOf ?? s.anyOf;
  if (alts) return alts.map(typeLabel).join(" | ");
  if (s.allOf) return s.allOf.map(typeLabel).join(" & ");
  const types = Array.isArray(s.type) ? s.type : s.type ? [s.type] : [];
  const nullable = types.includes("null");
  const base = types.filter((t) => t !== "null");
  let label: string;
  if (base[0] === "array") label = `${typeLabel(s.items)}[]`;
  else if (s.enum) label = s.enum.map((v) => (v === "" ? '""' : String(v))).join(" | ");
  else if (base[0] === "object" && !s.properties && typeof s.additionalProperties === "object")
    label = `map of ${typeLabel(s.additionalProperties)}`;
  else label = (base.join(" | ") || "object") + (s.format ? ` (${s.format})` : "");
  return nullable ? `${label} or null` : label;
}

/** nested is the schema worth expanding under a property, if any. */
export function nested(s: Schema | undefined): Schema | undefined {
  if (!s) return undefined;
  if (s.$ref || s.properties) return s;
  if (s.items && (s.items.$ref || s.items.properties)) return s.items;
  return undefined;
}
