import { existsSync } from "node:fs";
import { fileURLToPath } from "node:url";

export function findBinary(): string {
	const fromEnv = process.env.SNRY_MWP_BIN;
	if (fromEnv) return fromEnv;
	const bundled = fileURLToPath(new URL("../../bin/snry-mwp", import.meta.url));
	if (existsSync(bundled)) return bundled;
	return "snry-mwp";
}
