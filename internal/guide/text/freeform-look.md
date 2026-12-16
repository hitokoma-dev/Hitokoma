## The page's look

This is the guide for `STYLE`: send that as `style` to `create_page`. A freeform page has
a look of its own, chosen for its subject or by the owner. The hub gives it a plain base
and nothing more: Geist at 16 px with a line height of 1.6, Tailwind's `text-xs` and
`text-sm` raised to 13 and 15 px, and plain colours that follow the reader's light or dark
setting. The rest, spacing and layout included, is the page's. Its own part, with a
complete example, is at the end: start from the example's structure. (`page_guide` with
no style lists the styles.)

## Rules for a page with its own look

- **You own the frame, edge to edge.** Set the page's background on a wrapper that fills
  it (`min-h-screen`), and lay the page out yourself.
- **Light or dark, on purpose.** Until the page sets its own, it takes the hub's plain
  colours, which follow the reader's light or dark setting. A design with one scheme sets
  its background and text colours on the wrapper, with `colorScheme` to match, so it
  doesn't flip with the reader's setting.
- **Fonts:** Geist and Geist Mono are loaded (`font-sans`, `font-mono`), and the reader's
  own system fonts work, such as `ui-serif, Georgia, serif`, `ui-rounded` and
  `ui-monospace`. Web fonts don't load.
- **Pictures:** draw them with SVG, CSS (gradients, shapes, patterns), canvas or emoji,
  or embed small ones as `data:` URLs. Photos and images from other sites don't load,
  and the page's source, pictures included, is at most 256 KB.
- **The first screen, at both widths.** The frame is 388 CSS pixels wide on a phone and
  about 1,240 on a laptop. What the page is, and what to do on it, show on the first
  screen of both, and nothing is wider than the screen. Keep text off moving or busy
  art, where it's hard to read.
- **Motion** serves the page, and stops for a reader who asks for less: turn it off under
  `@media (prefers-reduced-motion: reduce)`, as the example does, or add it with
  Tailwind's `motion-safe:`.
- **Every control does something you can see.** A link to a part of the page is
  `href="#id"`; a link to an address elsewhere comes from the data (see "Links to
  sources"). Leave out a control that can't do anything here.
- **Say what's real.** A fact the request didn't give, such as a price, a date or a
  policy, is marked on the page as an example, and you tell the owner which ones you
  made up.

