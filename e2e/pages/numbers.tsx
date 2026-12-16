// The kit's charts that need no history, and the page's accent: Stats with a spark, a
// Meter in segments and one as a bar with a target, a Breakdown that folds its smallest
// parts and one whose parts are states with Status tones, a Trend that ends in its last
// value, one of bars, some of them zero, that marks the latest, one comparing two periods
// with the earlier one muted, a Sparkline in a table cell, and a theme
// colour class. The accent comes from the data, so a push can change it.

import { usePageData } from "hitokoma";
import {
  type Accent,
  Breakdown,
  DataTable,
  Grid,
  Headline,
  Meter,
  Page,
  Section,
  Sparkline,
  Stats,
  Status,
  type StatusTone,
  Trend,
} from "hitokoma/blocks";

type Data = {
  headline: string;
  accent?: Accent;
  errors: number;
  spark: number[];
  done: number;
  of: number;
  spent: number;
  budget: number;
  parts: { label: string; value: number }[];
  severity: { label: string; value: number; tone: StatusTone }[];
  days: { day: string; n: number }[];
  quiet: { day: string; n: number }[];
  periods: { week: string; current: number; previous: number }[];
  rows: { name: string; history: number[] }[];
};

export default function Numbers() {
  const d = usePageData<Data>();
  return (
    <Page accent={d.accent}>
      <Headline eyebrow="Kit check · numbers" title={d.headline} />
      <Stats
        items={[
          { label: "Errors", value: String(d.errors), spark: d.spark },
          { label: "Chores", value: `${d.done} of ${d.of}` },
        ]}
      />
      <Grid>
        <Section title="How far along">
          <Meter label="Chores done" value={d.done} max={d.of} />
          <Meter
            label="Budget spent"
            value={d.spent}
            max={d.budget}
            target={d.budget * 0.8}
            format={(n) => `€${n}`}
          />
        </Section>
        <Section title="Where the errors come from">
          <Breakdown items={d.parts} total="100 errors" />
        </Section>
      </Grid>
      <Section title="Open tickets by severity">
        <div data-testid="severity">
          <Breakdown items={d.severity} total="4 open tickets" />
        </div>
        <ul data-testid="dots">
          {d.severity.map((s) => (
            <li key={s.label}>
              <Status tone={s.tone}>{s.label}</Status>
            </li>
          ))}
        </ul>
      </Section>
      <Section title="Errors by day" layout="full">
        <div data-testid="area">
          <Trend data={d.days} x="day" y="n" kind="area" />
        </div>
      </Section>
      <Section title="Errors each day" layout="full">
        <div data-testid="bars">
          <Trend
            data={d.quiet}
            x="day"
            y="n"
            kind="bar"
            format={(n) => n.toLocaleString("en-US", { style: "currency", currency: "EUR" })}
          />
        </div>
      </Section>
      <Section title="This month against the last" layout="full">
        <div data-testid="periods">
          <Trend
            data={d.periods}
            x="week"
            kind="bar"
            series={[
              // Listed against A to Z, so the legend's order shows it follows the series.
              { key: "previous", label: "Previous 30 days", muted: true },
              { key: "current", label: "Last 30 days" },
            ]}
          />
        </div>
      </Section>
      <Section title="Services">
        <DataTable
          rows={d.rows}
          rowKey="name"
          columns={[
            { key: "name", label: "Service" },
            {
              key: "history",
              label: "Last 8 runs",
              format: (v) => <Sparkline values={v as number[]} />,
            },
          ]}
        />
      </Section>
      <p className="bg-chart-3/15" data-testid="tint">
        A theme colour, as a page's own drawing uses it
      </p>
    </Page>
  );
}
