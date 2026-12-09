import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import { findBinary } from "./bin.ts";

const scoutBuffer = 1024 * 1024;

function response(text: string) {
	return { content: [{ type: "text" as const, text }], details: undefined };
}

export default function (pi: ExtensionAPI) {
	const binary = findBinary();
	const run = async (tool: "files" | "search" | "read" | "skill", params: unknown, cwd: string, signal?: AbortSignal) => {
		const result = await pi.exec(binary, ["scout", tool, JSON.stringify(params)], { cwd, ...(signal ? { signal } : {}), maxBuffer: scoutBuffer });
		if (result.code !== 0) {
			const status = result.killed ? "was terminated" : `exited with code ${result.code}`;
			throw new Error(result.stderr.trim() || `"${binary} scout ${tool}" ${status}.`);
		}
		return response(result.stdout.replace(/\n$/, ""));
	};
	pi.registerTool({
		name: "scout_files",
		label: "Scout source paths",
		description: "List committed source paths in this repository filtered by a literal path fragment. Uncommitted and private files are out of scope.",
		parameters: Type.Object({ query: Type.String({ maxLength: 160 }) }),
		async execute(_id, params, signal, _onUpdate, ctx) {
			return run("files", params, ctx.cwd, signal);
		},
	});
	pi.registerTool({
		name: "scout_search",
		label: "Scout source search",
		description: "Find a literal symbol or phrase in committed source. Returns actual path:line matches. Narrow the search with a repo-relative file or directory path.",
		parameters: Type.Object({
			query: Type.String({ minLength: 2, maxLength: 160, pattern: "^[^\\r\\n]+$" }),
			path: Type.Optional(Type.String({ maxLength: 240, pattern: "^[\\w./+@ -]+$" })),
		}),
		async execute(_id, params, signal, _onUpdate, ctx) {
			return run("search", params, ctx.cwd, signal);
		},
	});
	pi.registerTool({
		name: "scout_read",
		label: "Scout source range",
		description: "Read a focused range of a committed source file, with real line numbers. No access to files outside the allowed source paths.",
		parameters: Type.Object({
			path: Type.String({ maxLength: 240 }),
			line: Type.Optional(Type.Integer({ minimum: 1 })),
			limit: Type.Optional(Type.Integer({ minimum: 1, maximum: 120 })),
		}),
		async execute(_id, params, signal, _onUpdate, ctx) {
			return run("read", params, ctx.cwd, signal);
		},
	});
	pi.registerTool({
		name: "scout_skill",
		label: "Scout installed skill",
		description: "Read a focused range of an installed agent skill by name, with real line numbers. Only SKILL.md and its Markdown or text references are readable.",
		parameters: Type.Object({
			name: Type.String({ maxLength: 80, pattern: "^[\\w.@:-]+$" }),
			path: Type.Optional(Type.String({ maxLength: 200 })),
			line: Type.Optional(Type.Integer({ minimum: 1 })),
			limit: Type.Optional(Type.Integer({ minimum: 1, maximum: 120 })),
		}),
		async execute(_id, params, signal, _onUpdate, ctx) {
			return run("skill", params, ctx.cwd, signal);
		},
	});
}
