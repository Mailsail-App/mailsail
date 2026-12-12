import { useQuery } from "@tanstack/react-query";

import { api, ApiError } from "../api";

export interface AIStatus {
  enabled: boolean;
}

export const aiStatusKey = ["ai-status"] as const;

/** Whether the workspace has a model for the assistant; the assistant stays hidden otherwise. */
export function useAIStatus() {
  return useQuery({ queryKey: aiStatusKey, queryFn: () => api<AIStatus>("GET", "/ai/status"), staleTime: 5 * 60_000, retry: false });
}

export interface AISettings {
  configured: boolean;
  provider?: "anthropic" | "openai";
  model?: string;
  base_url?: string;
  key_hint?: string;
  updated_at?: string;
  hosted?: boolean;
}

export interface AIUsageRow {
  day: string;
  user_id: string;
  email: string;
  display_name: string;
  requests: number;
  model_calls: number;
  input_tokens: number;
  output_tokens: number;
}

export interface ChatTurn {
  role: "user" | "assistant";
  text: string;
}

export interface DraftProposal {
  mailbox_id: string;
  in_reply_to?: string;
  to: string[];
  cc: string[];
  subject: string;
  text: string;
}

export interface EventProposal {
  calendar_id: string;
  summary: string;
  start: string;
  end: string;
  all_day: boolean;
  time_zone?: string;
  location?: string;
  description?: string;
  attendees?: string[];
}

export interface Proposal {
  id: string;
  kind: "reply_draft" | "event";
  draft?: DraftProposal;
  event?: EventProposal;
}

export interface ChatEvent {
  type: "text" | "tool" | "proposal" | "done" | "error";
  text?: string;
  tool?: string;
  proposal?: Proposal;
  error?: string;
}

export interface ChatRequest {
  messages: ChatTurn[];
  message_id?: string;
  time_zone?: string;
}

/**
 * Asks the assistant and calls onEvent for each event of the streamed answer.
 * Errors before the stream starts are thrown as ApiError.
 */
export async function streamChat(req: ChatRequest, onEvent: (e: ChatEvent) => void, signal?: AbortSignal): Promise<void> {
  let res: Response;
  try {
    res = await fetch("/api/v1/ai/chat", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json", Accept: "text/event-stream" },
      body: JSON.stringify(req),
      signal,
    });
  } catch (err) {
    if (signal?.aborted) throw err;
    throw new ApiError(0, "network", "Cannot reach the server.");
  }
  if (!res.ok || !res.body) {
    const data: unknown = await res.json().catch(() => null);
    const err = (data as { error?: { code?: string; message?: string } } | null)?.error;
    throw new ApiError(res.status, err?.code ?? "unknown", err?.message ?? res.statusText);
  }
  const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
  let buffer = "";
  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    buffer += value;
    let cut: number;
    while ((cut = buffer.indexOf("\n")) >= 0) {
      const line = buffer.slice(0, cut).trimEnd();
      buffer = buffer.slice(cut + 1);
      const ev = parseLine(line);
      if (ev) onEvent(ev);
    }
  }
  const ev = parseLine(buffer.trim());
  if (ev) onEvent(ev);
}

/** One `data:` line of the stream as an event; anything else is skipped. */
export function parseLine(line: string): ChatEvent | null {
  if (!line.startsWith("data:")) return null;
  try {
    const ev = JSON.parse(line.slice(5).trim()) as ChatEvent;
    return typeof ev?.type === "string" ? ev : null;
  } catch {
    return null;
  }
}
