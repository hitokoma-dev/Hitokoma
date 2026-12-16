// The agents' HTTP API, called the way an agent's code calls it: JSON, with the hub's key.
import { hubURL } from "../hub";

/** What the tests choose about a page. The rest is the same for all of them. */
export type NewPage = {
  /** The page's address, /p/<name>. The hub refuses a name already used. */
  name: string;
  title: string;
  /** The agent's name, as the page shows it; e2e unless it says. */
  agent?: string;
  /** The page's style; monitor unless it says. */
  style?: string;
  /** The page's TSX. */
  source: string;
  /** A JSON Schema for the page's data. Left out, any data fits. */
  data_schema?: unknown;
  /** Made-up data the page shows until real data comes. Left out, {} unless data is sent. */
  sample_data?: unknown;
  /** The page's real data, sent with the page: it shows it at once. */
  data?: unknown;
  /** When data was true: "now" or an RFC 3339 time. Required with data. */
  data_as_of?: string;
};

/** What the hub answers, as far as the tests read it. */
export type Created = { name: string; revision: number; page_url: string };

/** A page as the hub describes it to an agent, as far as the tests read it. */
export type PageInfo = Created & {
  title: string;
  /** True while the page has no data and shows its sample. */
  shows_sample: boolean;
};

/** A page as GET returns it: everything an agent needs to change it. */
export type PageDetail = PageInfo & {
  source: string;
  data_schema: unknown;
  sample_data: unknown;
  /** The data the page shows now. Left out while it shows its sample. */
  data?: unknown;
  data_as_of?: string;
  /** What the page's code kept for its owner. Left out while nothing is kept. */
  state?: unknown;
  state_saved_at?: string;
};

/** One run's data, as PUT …/data takes it. */
export type Push = {
  /** Left out for a failed run. */
  data?: unknown;
  /** When the data was true: an RFC 3339 time. Required with data. */
  data_as_of?: string;
  run_status?: "complete" | "partial" | "failed";
  next_update_due?: string;
  change_note?: string;
};

/** What the page now says about its data. */
export type Freshness = {
  data_as_of?: string;
  run_status: string;
  received_at: string;
  next_update_due?: string;
  change_note?: string;
};

export type Pushed = { name: string; page_url: string; freshness: Freshness };

/** A change to a page, as PATCH takes it: the revision it was built on, and only what changes. */
export type Change = {
  /** The page's revision when the agent read it. The hub refuses a change without it. */
  base_revision?: number;
  title?: string;
  style?: string;
  /** The whole revised TSX. Not with edits. */
  source?: string;
  /** Exact replacements in the source: each old appears there once. */
  edits?: { old: string; new: string }[];
  data_schema?: unknown;
  sample_data?: unknown;
  /** The page's data in the new shape, when data_schema changes so its data no longer fits. */
  data?: unknown;
  data_as_of?: string;
  /** Or clear the data that no longer fits: the page shows its sample until the next push. */
  clear_data?: boolean;
  /** Clear what the page's code kept for its owner. */
  clear_state?: boolean;
};

/**
 * What the hub answered: its status and its JSON. When it refuses, the JSON is the reason,
 * and for data that doesn't match the page's data shape, the reasons one by one.
 */
export type Answer<T> = {
  status: number;
  body: Partial<T> & { error?: string; reasons?: string[] };
};

async function call<T>(method: string, path: string, body?: unknown): Promise<Answer<T>> {
  const res = await fetch(`${hubURL}/api/v1/${path}`, {
    method,
    headers: {
      Authorization: `Bearer ${process.env.HITOKOMA_E2E_KEY}`,
      "Content-Type": "application/json",
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await res.text();
  try {
    return { status: res.status, body: JSON.parse(text) };
  } catch {
    // The API answers in JSON; anything else is shown as it came, as the reason.
    return { status: res.status, body: { error: text } as Answer<T>["body"] };
  }
}

/**
 * Creates a page the way an agent's code does: a POST to the HTTP API with the hub's key.
 * Throws with the hub's reason if it refuses.
 */
export async function createPage(page: NewPage): Promise<Created> {
  const { status, body } = await call<Created>("POST", "pages", {
    agent: "e2e",
    style: "monitor",
    data_schema: {},
    // A page sent with its data needs no sample: the hub keeps that data as one.
    ...(page.data === undefined ? { sample_data: {} } : {}),
    ...page,
  });
  if (status !== 201) {
    throw new Error(`create ${page.name}: HTTP ${status}: ${JSON.stringify(body)}`);
  }
  return body as Created;
}

/** Reads a page back, as an agent does before changing it. 404 once it's deleted. */
export function getPage(name: string): Promise<Answer<PageDetail>> {
  return call("GET", `pages/${name}`);
}

/**
 * Sends one run's data, or says the run failed. JSON.stringify writes an object's keys in
 * the order the test wrote them, so that's the order the hub receives.
 */
export function pushData(name: string, push: Push): Promise<Answer<Pushed>> {
  return call("PUT", `pages/${name}/data`, push);
}

/** Changes a page. The hub refuses a change built on a revision that isn't the page's. */
export function updatePage(name: string, change: Change): Promise<Answer<PageInfo>> {
  return call("PATCH", `pages/${name}`, change);
}

/** One of the owner's messages as an agent collects it. */
export type Collected = {
  /** What a reply names. */
  id: number;
  page: string;
  page_title: string;
  /** What the owner typed; for a button's answer, its action and item. */
  text: string;
  /** A button's answer: the button's action, and the value from the page's data it's about. */
  action?: string;
  item?: string;
  sent_at: string;
  /** The conversation before a typed message, oldest first. A button's answer has none. */
  history: {
    id: number;
    from: "owner" | "agent";
    text: string;
    action?: string;
    item?: string;
    reply_to?: number;
    sent_at: string;
  }[];
};

/** Which of a page's messages an agent asks for. */
export type Collect = {
  /** Seconds to wait when none is there. The hub waits 50 at most. */
  wait?: number;
  /** A button's action, for its answers. Left out, the messages the owner typed. */
  action?: string;
  limit?: number;
};

/**
 * Collects a page's messages that have no reply yet, as an agent's code does. It's a POST:
 * what it returns is the collector's alone for two minutes. The whole answer, for the
 * tests of what the hub refuses.
 */
export function collecting(
  name: string,
  ask: Collect = {},
): Promise<Answer<{ messages: Collected[] }>> {
  const query = new URLSearchParams(Object.entries(ask).map(([k, v]) => [k, String(v)]));
  return call("POST", `pages/${name}/messages/collect?${query}`);
}

/** Collects a page's messages, and throws with the hub's reason if it refuses. */
export async function collect(name: string, ask: Collect = {}): Promise<Collected[]> {
  const { status, body } = await collecting(name, ask);
  if (status !== 200 || !body.messages) {
    throw new Error(`collect ${name}: HTTP ${status}: ${JSON.stringify(body)}`);
  }
  return body.messages;
}

/** Where a reply went. */
export type Replied = { id: number; reply_to: number; page: string };

/**
 * Replies to one of the owner's messages, as an agent's code does. key names the reply, so
 * sending it again stores it once.
 */
export function reply(id: number | string, text: string, key?: string): Promise<Answer<Replied>> {
  return call("POST", `messages/${id}/reply`, key === undefined ? { text } : { text, key });
}

/** One poll of a page's page_message event, as an assistant's client makes it. */
export type Polled = {
  cursor: string;
  events: { eventId: string; data: { page: string; message_id: number } }[];
};

/**
 * Polls a page's page_message event over MCP, as a client subscribed to it does every few
 * seconds. With no cursor it starts from now. Throws with the hub's reason if it refuses.
 */
export async function pollMessages(name: string, cursor: string | null = null): Promise<Polled> {
  const version = "2026-07-28";
  const res = await fetch(`${hubURL}/mcp`, {
    method: "POST",
    headers: {
      Authorization: `Bearer ${process.env.HITOKOMA_E2E_KEY}`,
      "Content-Type": "application/json",
      Accept: "application/json, text/event-stream",
      "Mcp-Protocol-Version": version,
      "Mcp-Method": "events/poll",
      "Mcp-Name": "page_message",
    },
    body: JSON.stringify({
      jsonrpc: "2.0",
      id: 1,
      method: "events/poll",
      params: {
        name: "page_message",
        arguments: { page: name },
        cursor,
        _meta: {
          "io.modelcontextprotocol/protocolVersion": version,
          "io.modelcontextprotocol/clientCapabilities": {},
          "io.modelcontextprotocol/clientInfo": { name: "e2e", version: "0" },
        },
      },
    }),
  });
  const text = await res.text();
  // The answer is JSON, or one server-sent event holding it.
  const json = text.includes("data: ") ? text.split("data: ")[1].split("\n")[0] : text;
  const answer = JSON.parse(json);
  if (!answer.result) {
    throw new Error(`events/poll ${name}: HTTP ${res.status}: ${json}`);
  }
  return answer.result;
}
