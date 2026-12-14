// Some npm packages ship Go files. A go.mod inside node_modules makes it a
// separate module, so `go test ./...` and golangci-lint skip it.
import { existsSync, writeFileSync } from "node:fs";
const target = new URL("../node_modules/go.mod", import.meta.url);
if (existsSync(new URL("../node_modules", import.meta.url))) {
  writeFileSync(target, "module ignore_node_modules\n");
}
