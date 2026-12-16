// Forms as a model writes them: one whose onSubmit keeps what was typed in the page, and
// one nobody handles. The sealed frame allows forms so the first works; its policy sends
// the second's submission nowhere.
import { useState } from "react";

export default function FormPage() {
  const [items, setItems] = useState<string[]>([]);
  const [text, setText] = useState("");
  return (
    <div className="p-4 text-sm">
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (text) setItems([...items, text]);
          setText("");
        }}
      >
        <label>
          Item <input value={text} onChange={(e) => setText(e.target.value)} />
        </label>
        <button type="submit">Add</button>
      </form>
      <ul>
        {items.map((i) => (
          <li key={i}>{i}</li>
        ))}
      </ul>
      <form>
        <input name="q" aria-label="Query" defaultValue="anything" />
        <button type="submit">Search</button>
      </form>
    </div>
  );
}
