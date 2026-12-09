import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

function record(value: unknown): value is Record<string, unknown> {
	return typeof value === "object" && value !== null && !Array.isArray(value);
}

export default function (pi: ExtensionAPI) {
	const cap = Number.parseInt(process.env.SNRY_MWP_MAX_TOKENS ?? "", 10);
	if (!Number.isFinite(cap) || cap <= 0) return;

	pi.on("before_provider_request", ({ payload }) => {
		if (!record(payload)) return;
		const result = { ...payload };
		for (const field of ["max_tokens", "max_completion_tokens", "max_output_tokens"]) {
			const value = result[field];
			if (typeof value === "number" && value > cap) result[field] = cap;
		}
		const { thinking, max_tokens } = result;
		if (record(thinking) && typeof thinking.budget_tokens === "number" && typeof max_tokens === "number" && thinking.budget_tokens >= max_tokens) {
			if (max_tokens <= 1024) delete result.thinking;
			else result.thinking = { ...thinking, budget_tokens: max_tokens - 1 };
		}
		return result;
	});
}
