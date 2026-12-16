// A share link carries its token after the #, the one part of an address a browser never
// sends: so the token is in no request line and no log on the way. This hands it to the
// hub, which answers with the page's cookie, and loads the address again to show the page.
// The token stays in the address bar: that's the link, and the reader may want to copy it.
const show = (id) => {
  for (const part of document.querySelectorAll("main > div")) part.hidden = part.id !== id;
};

const name = location.pathname.split("/")[2];
const token = location.hash.slice(1);

// Hands the token to the hub; the answer is 204 with the page's cookie, or 404.
const handOver = () =>
  fetch(`/s/${name}`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ token }),
  });

async function open() {
  if (!token) return show("no-page");
  try {
    const res = await handOver();
    if (res.status === 404) return show("no-page");
    if (!res.ok) return show("no-hub");
    // The hub sent the cookie. A browser that kept it gets the page on loading the address
    // again; one that didn't would only come back here, so it's told why instead.
    const kept = await fetch(`/shared/${name}/data`, { method: "HEAD" });
    if (kept.ok) return location.reload();
    if (kept.status !== 404) return show("no-hub");
    // The hub knows no visitor here: the browser didn't keep the cookie, or the link
    // stopped working in this very moment. Whether the token still opens the page tells
    // the two apart.
    show((await handOver()).status === 404 ? "no-page" : "no-cookies");
  } catch {
    show("no-hub");
  }
}

// Another link pasted over this one changes only what's after the #, which loads nothing
// by itself.
addEventListener("hashchange", () => location.reload());

open();
