## Style: brief

**For a page that explains one conclusion:** what an analysis found, what an incident
was, what changed this week and why it matters. The reader should know the answer from
the first screen and find the evidence below it. The conclusion set large, a reading
measure, and each section's heading beside its evidence on wide screens.

### How a brief is built

1. **`Headline`.** `title` is the conclusion from `data.headline`. `eyebrow` says what
   and when ("Cloud costs · October 2026"). `lead` gives one or two sentences of context
   from the data. When one figure answers the question, put it beside the title as
   `aside={<BigNumber … />}`; otherwise leave `aside` out. Never a row of stats here.
   Give the figure a `spark` when the data has its history and no section draws that
   history as a `Trend`.
2. **Two to four `Section`s,** each one question with one piece of evidence: ranked bars
   for "where", a `Breakdown` for "what it's made of", a `Meter` for "how far along", a
   timeline for "when", findings for "what next", a small chart or table when nothing
   else fits. On wide screens the section's title sits beside its evidence,
   so keep titles short and leads to a sentence or two. Prose to read (a story, a letter,
   a write-up) goes in a `Section` with `layout="full"`, as plain `<p>` paragraphs, so it
   runs in one column at a reading width.
3. **End with what to do or what's next,** usually `Findings`, each linked to its
   source.

Keep it to what supports the conclusion. A brief isn't a dashboard: no filters, no tabs,
and no figure that doesn't change what the reader thinks.

### The example

A monthly cloud-cost brief: the conclusion with one figure, where the increase came from,
when it happened, and what to do next.

```tsx
import { usePageData } from "hitokoma";
import { BigNumber, Empty, Findings, Headline, Page, RankedBars, Section, Timeline } from "hitokoma/blocks";

type Data = {
  headline: string;
  summary: string;
  period: string;
  total: number;
  change: number;
  daily: number[];
  services: { name: string; change: number }[];
  events: { date: string; title: string; text?: string; harm?: boolean }[];
  actions: { title: string; why: string; ticket: string; ticket_url: string }[];
};

const usd = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD", maximumFractionDigits: 0 });
const usdShort = new Intl.NumberFormat("en-US", {
  style: "currency", currency: "USD", notation: "compact", maximumFractionDigits: 1,
});

export default function CloudCostBrief() {
  const data = usePageData<Data>();
  const top = [...data.services].sort((a, b) => b.change - a.change)[0];
  const share = top && data.change > 0 ? Math.round((top.change / data.change) * 100) : 0;

  return (
    <Page accent="amber">
      <Headline
        eyebrow={`Cloud costs · ${data.period}`}
        title={data.headline}
        lead={data.summary}
        aside={
          <BigNumber
            label="Up on last month"
            value={`+${usdShort.format(data.change)}`}
            detail={`${usd.format(data.total)} spent in ${data.period}, by day`}
            spark={data.daily}
          />
        }
      />

      <Section
        title="Where the increase came from"
        lead={top ? `${top.name} accounts for ${share}% of it.` : undefined}
      >
        {data.services.length === 0 ? (
          <Empty>No service's spend rose by more than $100.</Empty>
        ) : (
          <RankedBars
            items={data.services.map((s) => ({ label: s.name, value: s.change }))}
            format={(n) => `+${usdShort.format(n)}`}
            caption="Rise in monthly spend by service, largest first"
          />
        )}
      </Section>

      <Section title="When it happened" lead="The days daily spend moved.">
        <Timeline
          items={data.events.map((e) => ({
            time: e.date, title: e.title, text: e.text,
            tone: e.harm ? "negative" : undefined, mark: e.harm,
          }))}
        />
      </Section>

      <Section title="What to do next" lead="Most important first. Each links to its ticket.">
        <Findings
          items={data.actions.map((a) => ({
            title: a.title, why: a.why, source: { label: a.ticket, url: a.ticket_url },
          }))}
        />
      </Section>
    </Page>
  );
}
```

Its `sample_data` starts like this; every field is real-looking, and `headline` and
`summary` are what the agent's code would write this month:

```json
{
  "headline": "One service drove most of October's cost increase",
  "summary": "Spend rose 15% on September. Search indexing accounts for most of it, after a re-index was left running at full size for nine days.",
  "period": "October 2026",
  "total": 142300,
  "change": 18400,
  "daily": [4100, 4150, 4600, 5300, 5400, 5350, 5500, 5450, 5400, 5500, 5450, 4300, 4250, 4300],
  "services": [{ "name": "Search indexing", "change": 12900 }, { "name": "Object storage", "change": 3100 }],
  "events": [{ "date": "Oct 3", "title": "Full re-index started", "text": "Planned for one night.", "harm": true }],
  "actions": [{ "title": "Cap re-index workers at 8", "why": "The job ran at 64 workers for nine days.", "ticket": "OPS-412", "ticket_url": "https://tickets.example.com/OPS-412" }]
}
```
