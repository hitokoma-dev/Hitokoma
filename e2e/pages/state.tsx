// A page that keeps what its owner does on it, as a grocery list or a game would: ticks
// and added items kept with usePageState, added through a form. It counts how often it
// was handed its data, so a test can tell a save didn't hand it the data again.
import { usePageData, usePageState } from "hitokoma";
import { useRef, useState } from "react";

type Data = { items?: string[] };

export default function StatePage() {
  const data = usePageData<Data>();
  const [ticked, setTicked] = usePageState<string[]>("ticked", []);
  const [added, setAdded] = usePageState<string[]>("added", []);
  const [text, setText] = useState("");
  const seen = useRef<{ data: unknown; times: number }>({ data: undefined, times: 0 });
  if (seen.current.data !== data) seen.current = { data, times: seen.current.times + 1 };
  const items = [...(data?.items ?? []), ...added];
  return (
    <div className="p-4 text-sm">
      <p>state page</p>
      <p data-testid="handed">handed its data {seen.current.times}</p>
      <ul>
        {items.map((item) => (
          <li key={item}>
            <label>
              <input
                type="checkbox"
                checked={ticked.includes(item)}
                onChange={() =>
                  setTicked((t) => (t.includes(item) ? t.filter((x) => x !== item) : [...t, item]))
                }
              />{" "}
              {item}
            </label>
          </li>
        ))}
      </ul>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (text) setAdded((a) => [...a, text]);
          setText("");
        }}
      >
        <label>
          New item <input value={text} onChange={(e) => setText(e.target.value)} />
        </label>
        <button type="submit">Add</button>
      </form>
    </div>
  );
}
