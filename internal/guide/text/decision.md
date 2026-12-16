## Style: decision

**For a page that helps people choose between options:** vendors, plans, rollouts,
designs. The reader sees the recommendation first, then the options side by side
against the criteria that decide it, and can change what matters most to see how the
ranking moves. The inputs sit beside the options they drive.

### How a decision page is built

1. **`Headline`:** the recommendation as `title`, from `data.headline` ("Roll the new
   pricing out region by region"), the decision and its deadline as `eyebrow`, and the
   main reason as `lead`.
2. **`Split side="left"`:** the inputs in the `aside` (a labelled `hk-select`, such as
   "What matters most"), and in the main part:
   - a sentence saying how the options rank under the current input;
   - **`Compare`** with every option against the criteria, each criterion saying whether
     higher or lower is better, and the recommended option marked.
3. **A `Section`** with the reasons as `Findings`, each linked to its source, and a
   `Note` for what the comparison leaves out.

Every input must change something visible: the ranking sentence, and the order of the
options. Show the numbers each option is judged on, so the recommendation can be
checked.

### The example

Choosing how to roll out new pricing: three plans, a priority the reader can change,
and the reasons for the recommendation.

```tsx
import { useState } from "react";
import { usePageData } from "hitokoma";
import { Compare, Findings, Headline, Note, Page, Section, Split } from "hitokoma/blocks";

type Plan = {
  name: string;
  months_to_full_revenue: number;
  revenue_at_risk: number;
  support_tickets_per_week: number;
};
type Data = {
  headline: string;
  reason: string;
  decide_by: string;
  recommended: string;
  plans: Plan[];
  reasons: { title: string; why: string; doc: string; doc_url: string }[];
  left_out: string;
};

const usd = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD", notation: "compact" });
const criteria = [
  { key: "months_to_full_revenue", label: "Months to full revenue", better: "lower" as const },
  { key: "revenue_at_risk", label: "Revenue at risk", better: "lower" as const, format: (n: number) => usd.format(n) },
  { key: "support_tickets_per_week", label: "Extra support tickets a week", better: "lower" as const },
];
// How much each criterion counts, in the order above, for what the reader says matters.
const weights = { equal: [1, 1, 1], speed: [3, 1, 1], safety: [1, 3, 1], support: [1, 1, 3] };
type Priority = keyof typeof weights;

export default function PricingRollout() {
  const data = usePageData<Data>();
  const [priority, setPriority] = useState<Priority>("equal");
  // Lower is better on every criterion: score each plan by its share of the worst value.
  const worst = (key: keyof Plan) => Math.max(...data.plans.map((p) => Number(p[key])));
  const score = (p: Plan) =>
    criteria.reduce((sum, c, i) => sum + weights[priority][i] * (Number(p[c.key as keyof Plan]) / worst(c.key as keyof Plan)), 0);
  const ranked = [...data.plans].sort((a, b) => score(a) - score(b));

  return (
    <Page accent="blue">
      <Headline eyebrow={`Pricing rollout · decide by ${data.decide_by}`} title={data.headline} lead={data.reason} />

      <Split
        side="left"
        aside={
          <div>
            <label className="hk-eyebrow" htmlFor="priority">What matters most</label>
            <select id="priority" className="hk-select mt-2 w-full" value={priority}
              onChange={(e) => setPriority(e.target.value as Priority)}>
              <option value="equal">Everything equally</option>
              <option value="safety">Revenue at risk</option>
              <option value="speed">Time to full revenue</option>
              <option value="support">Support load</option>
            </select>
          </div>
        }
      >
        <p>Ranked that way: {ranked.map((p, i) => `${i + 1}. ${p.name}`).join(", ")}.</p>
        <Compare
          className="mt-6"
          criteria={criteria}
          options={ranked.map((p) => ({
            name: p.name,
            recommended: p.name === data.recommended,
            values: { months_to_full_revenue: p.months_to_full_revenue, revenue_at_risk: p.revenue_at_risk, support_tickets_per_week: p.support_tickets_per_week },
          }))}
        />
      </Split>

      <Section title="Why this plan" lead="Each reason links to the analysis behind it.">
        <Findings items={data.reasons.map((r) => ({ title: r.title, why: r.why, source: { label: r.doc, url: r.doc_url } }))} />
        <Note title="What this leaves out">{data.left_out}</Note>
      </Section>
    </Page>
  );
}
```

Its `sample_data` starts like this:

```json
{
  "headline": "Roll the new pricing out region by region",
  "reason": "It puts a tenth of the revenue at risk of a big-bang launch, for six weeks' delay.",
  "decide_by": "Dec 1",
  "recommended": "Region by region",
  "plans": [{ "name": "Region by region", "months_to_full_revenue": 3, "revenue_at_risk": 120000, "support_tickets_per_week": 40 }],
  "reasons": [{ "title": "Churn on price changes peaks in the first month", "why": "Last year's change lost 2.1% of accounts in its first 30 days.", "doc": "2025 pricing review", "doc_url": "https://docs.example.com/pricing-2025" }],
  "left_out": "Competitors' responses aren't modelled."
}
```
