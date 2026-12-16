## Style: app

**For a page its owner uses rather than reads:** a game, a tool, a list they keep, a
calculator. The owner does things on it, and the page remembers them. A modest headline
over the controls, at a width a hand can work in.

### How an app is built

1. **What it is and where things stand,** in a `Headline`: `title` says the state of
   play, worked out on the page ("3 of 9 left to buy", "Solved in 4 guesses"), not a
   label. Here, unlike the other styles, the headline isn't sent as `data.headline`: the
   agent's would be stale the moment the owner does something. Leave out `aside` and
   `lead` unless they say something the controls don't.
2. **The controls in one or two `Section`s.** Keep what the owner does with
   `usePageState`, so it survives a reload and shows in their other tabs: ticks, added
   items, guesses, settings. A `<form>` with `onSubmit` (and `event.preventDefault()`)
   takes typed input, on Enter and on its button. Use `<button className="hk-button">`,
   `<input className="hk-input">` and `<select className="hk-select">` so the controls
   match the page, and label every control.
3. **Data is what the agent sends,** such as the day's word, the suggested items or the
   prices. Send the starting content as `data` with `create_page` (what the owner asked
   for, or `{}` if the app needs no data, with `data_as_of: "now"`), so the app works at
   once for its owner and for anyone they share it with, and tell the owner which of it
   you made up. Made-up figures, such as prices, are `sample_data` instead: the app then
   works on that sample for its owner, and a shared link says "Waiting for the first
   data" until the agent sends data.

What the owner types isn't an answer: an answer can only be about a value in the data, so
a page can't ask the agent to act on a new item. What the page keeps, typed items
included, the agent can read with `get_page`. Anyone with the share link sees it once the
page has data, if the owner chose that when sharing. The owner asks the agent for changes
in the chat beside the page. A visitor's own changes stay on their screen.

A game fits on one screen, without scrolling, on a laptop. If it reads the keyboard,
call `event.preventDefault()` for the keys it uses, so Space and the arrow keys don't
scroll the page.

### The example

A shopping list: the agent suggests items, by aisle; the owner ticks them off and adds
their own.

```tsx
import { usePageData, usePageState } from "hitokoma";
import { Empty, Headline, Meter, Page, Section } from "hitokoma/blocks";
import { useState } from "react";

type Data = {
  store: string;
  suggested: { name: string; aisle: string }[];
};

export default function ShoppingList() {
  const data = usePageData<Data>();
  const [added, setAdded] = usePageState<string[]>("added", []);
  const [bought, setBought] = usePageState<string[]>("bought", []);
  const [text, setText] = useState("");

  const items = [
    ...data.suggested,
    ...added.map((name) => ({ name, aisle: "Added by you" })),
  ];
  const left = items.filter((i) => !bought.includes(i.name)).length;
  const aisles = [...new Set(items.map((i) => i.aisle))];
  const toggle = (name: string) =>
    setBought((b) => (b.includes(name) ? b.filter((x) => x !== name) : [...b, name]));

  return (
    <Page accent="violet">
      <Headline
        eyebrow={`Shopping · ${data.store}`}
        title={left === 0 ? "Everything's in the basket" : `${left} of ${items.length} left to buy`}
      />
      <Meter label="In the basket" value={items.length - left} max={items.length} className="mt-6" />

      <Section title="Add an item">
        <form
          className="flex gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            const name = text.trim();
            if (name && !items.some((i) => i.name === name)) setAdded((a) => [...a, name]);
            setText("");
          }}
        >
          <input
            className="hk-input"
            aria-label="Item"
            placeholder="Oat milk"
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
          <button type="submit" className="hk-button">
            Add
          </button>
        </form>
      </Section>

      {aisles.length === 0 ? (
        <Empty>Nothing on the list yet.</Empty>
      ) : (
        aisles.map((aisle) => (
          <Section key={aisle} title={aisle}>
            <ul className="grid gap-2">
              {items
                .filter((i) => i.aisle === aisle)
                .map((i) => (
                  <li key={i.name}>
                    <label className="flex items-center gap-3">
                      <input type="checkbox" checked={bought.includes(i.name)} onChange={() => toggle(i.name)} />
                      <span className={bought.includes(i.name) ? "text-muted-foreground line-through" : ""}>
                        {i.name}
                      </span>
                    </label>
                  </li>
                ))}
            </ul>
          </Section>
        ))
      )}
    </Page>
  );
}
```

Its starting content, sent as `data`, is what the agent would suggest this week:

```json
{
  "store": "Saturday market",
  "suggested": [
    { "name": "Oats", "aisle": "Breakfast" },
    { "name": "Milk", "aisle": "Dairy" },
    { "name": "Eggs", "aisle": "Dairy" },
    { "name": "Apples", "aisle": "Fruit and vegetables" }
  ]
}
```
