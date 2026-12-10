// Turns the search box's text into a JMAP Email/query filter.
//
//   from:ana to:team@x.co cc:… subject:"q3 plan" has:attachment
//   is:unread is:read is:starred after:2026-01-31 before:2026-03-01
//   in:inbox (a mailbox role) and free text, Chinese or English.

export type Filter = Record<string, unknown>;

/** Splits on spaces, keeping "quoted phrases" (also after an operator) together. */
export function tokenize(q: string): string[] {
  const out: string[] = [];
  const re = /(\S+?:)?"([^"]*)"?|\S+/g;
  for (const m of q.matchAll(re)) {
    if (m[2] !== undefined) out.push((m[1] ?? "") + m[2]);
    else out.push(m[0]);
  }
  return out.filter((t) => t !== "");
}

function day(value: string, end: boolean): string | null {
  const m = /^(\d{4})[-/](\d{1,2})[-/](\d{1,2})$/.exec(value);
  if (!m) return null;
  const d = new Date(Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3])));
  if (Number.isNaN(d.getTime())) return null;
  // "before:" a day means before its start; "after:" a day means after its end.
  if (end) d.setUTCDate(d.getUTCDate() + 1);
  return d.toISOString().replace(/\.\d{3}Z$/, "Z");
}

export interface ParsedSearch {
  filter: Filter | null;
  /** A mailbox role from in:, if given. */
  role: string | null;
}

/** Parses the search syntax. Unknown operators are searched as text. */
export function parseSearch(q: string, roles: Record<string, string> = {}): ParsedSearch {
  const conds: Filter[] = [];
  const words: string[] = [];
  let role: string | null = null;
  for (const tok of tokenize(q.trim())) {
    const i = tok.indexOf(":");
    const op = i > 0 ? tok.slice(0, i).toLowerCase() : "";
    const val = i > 0 ? tok.slice(i + 1) : tok;
    switch (op) {
      case "from":
      case "to":
      case "cc":
      case "bcc":
      case "subject":
      case "body":
        if (val) conds.push({ [op]: val });
        continue;
      case "has":
        if (val.toLowerCase() === "attachment") {
          conds.push({ hasAttachment: true });
          continue;
        }
        break;
      case "is":
        switch (val.toLowerCase()) {
          case "unread":
            conds.push({ notKeyword: "$seen" });
            continue;
          case "read":
            conds.push({ hasKeyword: "$seen" });
            continue;
          case "starred":
          case "flagged":
            conds.push({ hasKeyword: "$flagged" });
            continue;
        }
        break;
      case "after":
      case "before": {
        const d = day(val, op === "after");
        if (d) {
          conds.push({ [op]: d });
          continue;
        }
        break;
      }
      case "in": {
        const r = val.toLowerCase();
        if (roles[r]) {
          role = r;
          conds.push({ inMailbox: roles[r] });
          continue;
        }
        break;
      }
    }
    words.push(tok);
  }
  if (words.length) conds.push({ text: words.join(" ") });
  const filter = conds.length === 0 ? null : conds.length === 1 ? conds[0]! : { operator: "AND", conditions: conds };
  return { filter, role };
}
