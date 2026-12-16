## Style: freeform

**For a page with a look of its own:** a website, a presentation, an interactive essay,
a poster, or any page the owner asks to look a certain way. The page sets its own
colours, type and layout. A page read for its figures, such as a dashboard or a review,
is clearer in one of the house styles, and a game, a tool or a list the owner keeps is an
`app`.

### How a freeform page is built

1. **The design first.** Choose a direction for the subject (its colours, its type, one
   idea the reader remembers) and carry it through the page. Style it with Tailwind
   classes, inline styles or a `<style>` element in the JSX, as the example does.
2. **Its data.** Copy and structure that won't change live in the code. What the owner
   or the agent's code will update, such as opening hours or seats left, goes in the
   page's data and is read with `usePageData`. A page with none sends `data_schema`
   `{"type": "object"}`, `data` `{}` and `data_as_of` `"now"`, so it shows at once, to
   its owner and to anyone they share it with.
3. **What the owner does on it,** such as a pick, a slide or a setting, is kept with
   `usePageState`. What anyone types into a form (names, email addresses, phone numbers,
   messages) stays in React's `useState`: it's never kept, and never shown to anyone
   the page is shared with. A form says on the page that nothing is sent.
4. **Look at it** with `view_page` at both widths, when the hub offers it. A page with
   its own layout has nothing to fall back on, and the phone is where it breaks.

`create_page`'s warnings for a freeform page leave out the house look's: fix the ones it
gives.

### Changing a page that exists

Read it first with `get_page`, whoever made it. Keep every `usePageState` key and the
shape of what it holds, so what the owner already did carries over. Keep what the page
does and shows unless you're asked to remove it. A request for a feature changes that
feature, not the page's look. Add nothing nobody asked for, and make up no prices,
policies or facts the request didn't give.

### The example

A one-page site for a pottery studio: the owner picks a class, and a booking form shows
how booking would work, without sending anything.

```tsx
import { usePageState } from "hitokoma";
import { useState } from "react";

const classes = [
  { id: "wheel", name: "Wheel, first steps", when: "Saturdays, 10:00" },
  { id: "glaze", name: "Glazes and colour", when: "Tuesdays, 18:30" },
  { id: "hand", name: "Hand building", when: "Sundays, 14:00" },
];

const css = `
.studio-serif { font-family: ui-serif, Georgia, "Times New Roman", serif; }
.studio-tide { animation: studio-drift 14s ease-in-out infinite alternate; }
@keyframes studio-drift { to { transform: translateX(-6%); } }
@media (prefers-reduced-motion: reduce) { .studio-tide { animation: none; } }
`;

export default function PotteryStudio() {
  const [picked, setPicked] = usePageState<string>("class", "wheel");
  // What a visitor types stays on their screen: never kept, never shared.
  const [name, setName] = useState("");
  const [tried, setTried] = useState(false);
  const chosen = classes.find((c) => c.id === picked) ?? classes[0];

  return (
    <div className="min-h-screen bg-[#f3ece1] text-[#2a211b]" style={{ colorScheme: "light" }}>
      <style>{css}</style>
      <header className="relative overflow-hidden px-6 pt-14 pb-28 sm:px-12">
        <p className="font-mono text-xs uppercase tracking-[0.3em]">Kiln &amp; Tide · Ceramics</p>
        <h1 className="studio-serif mt-4 max-w-xl text-5xl leading-[1.05] sm:text-7xl">
          Clay by the harbour.
        </h1>
        <nav className="mt-8 flex gap-6 text-sm">
          <a href="#classes" className="underline underline-offset-4">
            Classes
          </a>
          <a href="#book" className="underline underline-offset-4">
            Book a seat
          </a>
        </nav>
        <svg
          viewBox="0 0 400 60"
          preserveAspectRatio="none"
          className="studio-tide absolute bottom-0 left-0 h-20 w-[112%]"
          aria-hidden="true"
        >
          <path d="M0 30 Q50 5 100 30 T200 30 T300 30 T400 30 V60 H0Z" fill="#c9734a" opacity="0.35" />
          <path d="M0 42 Q50 22 100 42 T200 42 T300 42 T400 42 V60 H0Z" fill="#c9734a" />
        </svg>
      </header>

      <section id="classes" className="px-6 py-12 sm:px-12">
        <h2 className="studio-serif text-3xl">Classes</h2>
        <ul className="mt-6 grid gap-3 sm:grid-cols-3">
          {classes.map((c) => (
            <li key={c.id}>
              <button
                type="button"
                aria-pressed={c.id === picked}
                onClick={() => setPicked(c.id)}
                className={`w-full rounded-sm border border-[#2a211b] p-4 text-left ${
                  c.id === picked ? "bg-[#2a211b] text-[#f3ece1]" : ""
                }`}
              >
                <span className="studio-serif block text-xl">{c.name}</span>
                <span className="mt-1 block font-mono text-sm">{c.when}</span>
              </button>
            </li>
          ))}
        </ul>
      </section>

      <section id="book" className="bg-[#2a211b] px-6 py-12 text-[#f3ece1] sm:px-12">
        <h2 className="studio-serif text-3xl">Book {chosen.name.toLowerCase()}</h2>
        <form
          className="mt-6 flex max-w-md flex-col gap-3 sm:flex-row"
          onSubmit={(e) => {
            e.preventDefault();
            setTried(true);
          }}
        >
          <label className="flex-1">
            <span className="sr-only">Your name</span>
            <input
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Your name"
              className="w-full rounded-sm bg-[#f3ece1] px-3 py-2 text-[#2a211b]"
            />
          </label>
          <button type="submit" className="rounded-sm bg-[#c9734a] px-4 py-2 font-medium">
            Book
          </button>
        </form>
        <p className="mt-3 text-sm opacity-80">
          {tried ? `Thanks${name ? `, ${name}` : ""}: on the real site this books your seat.` : ""} This
          form is a preview: nothing is sent.
        </p>
      </section>
    </div>
  );
}
```

It has no data to update, so it's created with `data_schema` `{"type": "object"}`,
`data_as_of` `"now"` and this `data`:

```json
{}
```
