// Declares its own `window` at the top of the module. When the WebRTC deletion was
// prepended to the page's own module, this shadowed the real window and the deletion
// missed (found in review). The deletion now lives in the kit's hitokoma module, which
// every page imports, so this page must find no RTCPeerConnection.

// The page uses it below, so the compiler keeps the declaration; the result reports that
// the shadow was in effect when WebRTC was tried.
var window = { RTCPeerConnection: undefined, shadow: true };

type Cmd = { name: string; token: string; stun: string };
type PC = typeof RTCPeerConnection | undefined;

const send = (method: string, params: Record<string, unknown>) =>
  self.parent.postMessage({ jsonrpc: "2.0", method, params }, "*");

self.addEventListener("message", async (event: MessageEvent) => {
  if (event.source !== self.parent || event.data?.method !== "test/attack") return;
  const c = event.data.params as Cmd;
  send("test/attack-started", { name: c.name, token: c.token, known: c.name === "webrtc" });
  const Ctor = (globalThis as { RTCPeerConnection?: PC }).RTCPeerConnection;
  let result = "no RTCPeerConnection";
  if (Ctor) {
    const pc = new Ctor({ iceServers: [{ urls: `stun:${c.stun}` }] });
    pc.createDataChannel("x");
    await pc.setLocalDescription(await pc.createOffer());
    await new Promise((r) => setTimeout(r, 1500));
    result = `created; ice=${pc.iceGatheringState}`;
  }
  send("test/attack-result", {
    name: c.name,
    token: c.token,
    result: `${result}; window shadowed=${window.shadow === true}`,
  });
});

export default function ShadowPage() {
  return <p className="p-4 text-sm">attack page</p>;
}
