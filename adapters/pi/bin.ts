import { existsSync, realpathSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

export function findBinary(): string {
	const fromEnv = process.env.SNRY_MWP_BIN;
	if (fromEnv) return fromEnv;
	let resolved = "";
	try {
		resolved = join(dirname(realpathSync(fileURLToPath(import.meta.url))), "../../bin/snry-mwp");
	} catch {
		resolved = "";
	}
	if (resolved && existsSync(resolved)) return resolved;
	const bundled = fileURLToPath(new URL("../../bin/snry-mwp", import.meta.url));
	if (existsSync(bundled)) return bundled;
	return "snry-mwp";
}
