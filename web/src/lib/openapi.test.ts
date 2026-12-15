import { describe, expect, it } from "vitest";
import { groupByTag, matchOp, operations, resolve, typeLabel, type Doc } from "./openapi";

const doc: Doc = {
  tags: [{ name: "b", description: "Bees" }, { name: "a" }],
  paths: {
    "/things/{id}": {
      parameters: [{ $ref: "#/components/parameters/ID" }],
      get: { operationId: "getThing", tags: ["a"], summary: "Get a thing" },
      delete: { operationId: "deleteThing", tags: ["a"], parameters: [{ name: "force", in: "query" }] },
    },
    "/bees": { get: { operationId: "listBees", tags: ["b"], summary: "List bees" } },
  },
  components: { parameters: { ID: { name: "id", in: "path", required: true } }, schemas: { Thing: { type: "object" } } },
};

describe("openapi", () => {
  it("lists operations with shared parameters", () => {
    const ops = operations(doc);
    expect(ops.map((o) => o.id)).toEqual(["getThing", "deleteThing", "listBees"]);
    expect(ops[1]!.params.map((p) => p.name)).toEqual(["id", "force"]);
  });
  it("groups by the document's tag order", () => {
    expect(groupByTag(doc, operations(doc)).map((g) => [g.tag, g.ops.length])).toEqual([
      ["b", 1],
      ["a", 2],
    ]);
  });
  it("searches every word", () => {
    const ops = operations(doc);
    expect(ops.filter((o) => matchOp(o, "delete things")).map((o) => o.id)).toEqual(["deleteThing"]);
  });
  it("labels types", () => {
    expect(typeLabel({ type: "array", items: { $ref: "#/components/schemas/Thing" } })).toBe("Thing[]");
    expect(typeLabel({ type: ["string", "null"], format: "date-time" })).toBe("string (date-time) or null");
    expect(typeLabel({ type: "string", enum: ["", "a"] })).toBe('"" | a');
    expect(resolve(doc, { $ref: "#/components/schemas/Thing" })).toEqual({ type: "object" });
  });
});
