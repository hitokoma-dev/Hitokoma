// After Allow, the app waits for its answer at its own address: go there. The link stays
// on the screen for a browser that doesn't move.
const go = document.getElementById("continue");
if (go?.hasAttribute("data-auto")) location.assign(go.href);
