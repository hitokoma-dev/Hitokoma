// A page that throws while rendering. The frame must say so, with the message, instead of
// staying blank.
export default function Broken(): never {
  throw new Error("broken on purpose");
}
