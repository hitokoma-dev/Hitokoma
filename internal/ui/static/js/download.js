// The files a reader can save for the data a page shows. They're made here, on the hub's
// page, from the data it delivered to the frame; the sealed page can't start a download.

// Written as an escape: the character itself is invisible in an editor.
const BOM = "\uFEFF";

/**
 * The most cells a CSV may have. A list whose rows each have keys of their own makes a
 * table as wide as all of them together, and building it would hang the tab: past this,
 * the list is offered in the JSON file only.
 */
export const MAX_CSV_CELLS = 200_000;

/**
 * Each list of rows (an array of objects at the top of the data, or the data itself)
 * becomes a CSV for spreadsheets, and everything the agent sent becomes one JSON file.
 *
 * A file's text is made when it's asked for (text()), not when the list is shown.
 *
 * @param {unknown} data
 * @param {string} title
 * @param {string} [asOf]
 * @returns {{ name: string, about: string, type: string, text: () => string }[]}
 */
export function downloads(data, title, asOf) {
  const page = slug(title, "page");
  const date = day(asOf);
  const end = date ? `-${date}` : "";
  const lists = rowLists(data).filter(
    ({ rows }) => rows.length * columns(rows).length <= MAX_CSV_CELLS,
  );
  const csvs = lists.map(({ key, rows }) => ({
    name: lists.length === 1 ? `${page}${end}.csv` : `${page}-${slug(key, "rows")}${end}.csv`,
    about: `${rows.length} ${rows.length === 1 ? "row" : "rows"}, for spreadsheets`,
    type: "text/csv;charset=utf-8",
    text: () => toCSV(rows),
  }));
  return [
    ...csvs,
    {
      name: `${page}${end}.json`,
      about: "Everything the agent sent",
      type: "application/json",
      text: () => `${JSON.stringify(data, null, 2)}\n`,
    },
  ];
}

// Every key in a list's rows, in the order first seen: the table's columns.
const columns = (rows) => [...new Set(rows.flatMap((row) => Object.keys(row)))];

/**
 * The lists of rows in the data, named by their key ("" when the data is the list).
 *
 * @param {unknown} data
 * @returns {{ key: string, rows: Record<string, unknown>[] }[]}
 */
export function rowLists(data) {
  if (isRows(data)) return [{ key: "", rows: data }];
  if (!isRow(data)) return [];
  return Object.entries(data).flatMap(([key, v]) => (isRows(v) ? [{ key, rows: v }] : []));
}

const isRow = (v) => typeof v === "object" && v !== null && !Array.isArray(v);
const isRows = (v) => Array.isArray(v) && v.length > 0 && v.every(isRow);

/**
 * Rows as CSV (RFC 4180): a header of every key in the order first seen, CRLF line
 * endings, and a byte-order mark so spreadsheets read UTF-8. Nested values are written as
 * JSON.
 *
 * @param {Record<string, unknown>[]} rows
 * @returns {string}
 */
export function toCSV(rows) {
  const header = columns(rows);
  const records = [header.map(field), ...rows.map((row) => header.map((key) => cell(row[key])))];
  return `${BOM}${records.map((fields) => fields.join(",")).join("\r\n")}\r\n`;
}

function cell(v) {
  if (v === null || v === undefined) return "";
  if (typeof v === "number" || typeof v === "boolean") return String(v);
  return field(typeof v === "string" ? v : JSON.stringify(v));
}

// One quoted-if-needed field. Text a spreadsheet would run as a formula gets a leading
// apostrophe, because the agent's data is opened in spreadsheets; numbers never reach
// here, so a real -5 stays a number.
function field(text) {
  const safe = /^[=+\-@\t\r]/.test(text) ? `'${text}` : text;
  return /[",\r\n]/.test(safe) ? `"${safe.replaceAll('"', '""')}"` : safe;
}

/**
 * A file-name-safe version of a title or key: lowercase letters, digits and hyphens.
 *
 * @param {string} text
 * @param {string} fallback
 * @returns {string}
 */
export function slug(text, fallback) {
  const s = text
    .normalize("NFKD")
    .replace(/[̀-ͯ]/g, "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .slice(0, 60)
    .replace(/^-+|-+$/g, "");
  return s || fallback;
}

// The local date of a timestamp, as YYYY-MM-DD, or "" when there's none.
function day(iso) {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const pad = (n) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

/**
 * Saves a file through a temporary link, so nothing is fetched or sent anywhere.
 *
 * @param {{ name: string, type: string, text: () => string }} f
 */
export function save(f) {
  const url = URL.createObjectURL(new Blob([f.text()], { type: f.type }));
  const a = document.createElement("a");
  a.href = url;
  a.download = f.name;
  document.body.append(a);
  a.click();
  a.remove();
  // Firefox reads the file after the click returns, so the address stays alive a while.
  setTimeout(() => URL.revokeObjectURL(url), 60_000);
}
