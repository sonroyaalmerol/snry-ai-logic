import { randomUUID } from "node:crypto";
import { mkdir, writeFile } from "node:fs/promises";
import { join } from "node:path";

export async function writeWorkerArtifact(output: string, name: string, content: string) {
	await mkdir(output, { recursive: true, mode: 0o700 });
	const path = join(output, `${name}.md`);
	const options = { mode: 0o600, flag: "wx" };
	try {
		await writeFile(path, content, options);
		return path;
	} catch (error) {
		if ((error as NodeJS.ErrnoException).code !== "EEXIST") throw error;
		const followup = join(output, `${name}-${randomUUID()}.md`);
		await writeFile(followup, content, options);
		return followup;
	}
}
