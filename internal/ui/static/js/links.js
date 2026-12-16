// Links to sources. A sealed page never opens a link: it asks the hub's page, which opens
// only an address the agent sent, after the reader confirms. The check runs here, against
// the data this page delivered into the frame, so no address is ever sent to the server.

/** The longest address the hub opens. */
export const MAX_LINK = 2000;

/**
 * Decides whether the frame may open url. It must be a plain https address, and a whole
 * text value somewhere in data, the data the hub delivered to that frame. Compared
 * exactly, query and fragment included: a page can't build an address, add data to one,
 * or open one the agent didn't send. site is the host as the browser reads it, in ASCII
 * (punycode for international names), for the dialog.
 *
 * @param {unknown} url
 * @param {unknown} data
 * @returns {{ ok: true, url: string, site: string } | { ok: false, reason: string }}
 */
export function checkLink(url, data) {
  if (typeof url !== "string" || url === "") return { ok: false, reason: "That isn't an address." };
  if (url.length > MAX_LINK) return { ok: false, reason: "That address is too long to open." };
  // Browsers and servers read these differently, so an address with them is never opened.
  // biome-ignore lint/suspicious/noControlCharactersInRegex: control characters are what this refuses
  if (/[\s\u0000-\u001f\u007f\\]/.test(url)) {
    return { ok: false, reason: "That address has characters the hub doesn't open." };
  }
  if (!url.startsWith("https://")) return { ok: false, reason: "Only https addresses open." };
  let parsed;
  try {
    parsed = new URL(url);
  } catch {
    return { ok: false, reason: "That isn't an address." };
  }
  if (parsed.protocol !== "https:" || parsed.hostname === "") {
    return { ok: false, reason: "Only https addresses open." };
  }
  if (parsed.username !== "" || parsed.password !== "") {
    return { ok: false, reason: "Addresses with a user name or password don't open." };
  }
  if (!inData(url, data)) {
    return {
      ok: false,
      reason:
        "This page can only open addresses the agent sent in its data, each as a value of its own.",
    };
  }
  return { ok: true, url, site: parsed.hostname };
}

/**
 * Whether value appears as a whole string value in data, at any depth. Keys don't count.
 *
 * @param {string} value
 * @param {unknown} data
 * @returns {boolean}
 */
export function inData(value, data) {
  if (typeof data === "string") return data === value;
  if (Array.isArray(data)) return data.some((item) => inData(value, item));
  if (data !== null && typeof data === "object") {
    return Object.values(data).some((item) => inData(value, item));
  }
  return false;
}
