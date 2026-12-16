// The home screen: times in the reader's own words, the search box, and Revoke for the
// connected apps.
import { el } from "./dom.js";
import { localTimes } from "./format.js";

localTimes();
// "2 minutes ago" goes on being true only if it's said again.
setInterval(localTimes, 60_000);

// The search box: every word typed must be in a page's title, agent or headline.
const box = document.getElementById("find");
const cards = document.getElementById("cards");
const none = document.getElementById("no-match");

if (box && cards) {
  box.addEventListener("input", () => {
    const words = box.value.toLowerCase().split(/\s+/).filter(Boolean);
    let shown = 0;
    for (const card of cards.children) {
      const text = card.dataset.find ?? "";
      const match = words.every((w) => text.includes(w));
      card.hidden = !match;
      if (match) shown++;
    }
    none.hidden = shown > 0;
  });
}

// Connected apps: Revoke ends one app's access. The row says what happened, in its place.
const apps = document.getElementById("apps");

apps?.addEventListener("click", async (event) => {
  const button = event.target.closest("button[data-revoke]");
  if (!button) return;
  const row = button.closest("li");
  const said =
    row.querySelector("[role=status]") ?? el("p", { class: "small app-said", role: "status" });
  row.append(said);
  button.disabled = true;
  let res;
  try {
    res = await fetch("/apps/revoke", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id: row.dataset.id }),
    });
  } catch {
    said.textContent = "The hub didn't answer. Check that it's running, then try again.";
    button.disabled = false;
    return;
  }
  if (res.ok || res.status === 404) {
    button.remove();
    said.textContent =
      "Revoked: its next request is refused. To use it again, connect it again from the app.";
    return;
  }
  const answer = await res.json().catch(() => ({}));
  said.textContent =
    answer.error ?? `The hub answered ${res.status}. Reload the page and try again.`;
  button.disabled = false;
});
