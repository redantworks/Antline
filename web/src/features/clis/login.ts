import type { Credential } from "@/features/clis/api";

const ALL: Credential["method"][] = ["token", "api_key", "import"];

// What each adapter accepts. An unknown CLI is offered everything and the
// server rejects what it cannot use.
const METHODS: Record<string, Credential["method"][]> = {
  claude: ["token", "api_key"],
  codex: ["api_key", "token"],
  muse: ["api_key"],
  opencode: ["import"],
  agy: ["api_key"], // a Google sign-in is `agy login` by hand
};

export const loginMethods = (name: string): Credential["method"][] => METHODS[name] ?? ALL;
