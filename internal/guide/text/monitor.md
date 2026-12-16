## Style: monitor

**For a page people check again and again to watch something change:** counts, trends
and a list that the agent refreshes on each run, such as open incidents, failing jobs or
weekly signups. The reader scans it in seconds: is anything wrong, and where? A compact
dashboard: a modest headline with its controls beside it, a row of figures, then
panels.

### How a monitor is built

1. **`Headline`** with the state of things as its title, from `data.headline` ("2 of 38
   nightly jobs failed and 3 ran late"), what and when as its `eyebrow` (the period the
   data covers: the hub already shows above the page when it was sent, so the data needs
   no time of its own for that), and any period filter in `actions`. No `lead` unless
   something needs explaining, and no `aside`: a monitor's figures go in `Stats`, below
   it.
2. **`Stats`,** when figures that answer "is anything wrong?" aren't drawn by a panel
   below (a total over the period, the worst case, the oldest): two to four, worst
   first, with `lead` on the one that matters most. Leave it out when the headline and
   the panels already say it. A `spark` draws a figure's recent history when
   the agent's code has it and no panel charts it, and a `Change` in its `detail` says
   which way it moved.
3. **Panels,** each a `Section`, chosen from what the numbers are (see "Show numbers as
   shapes"), not from a template: a `Breakdown` when the things watched fall into states
   or causes, a `Meter` for a count against a limit, `RankedBars` for the worst few, a
   `Trend` for history (bars to count events, a line for a level), a `Schedule` for when
   things ran. Put two that belong together side by side in a `Grid`. The panels come
   before the table, so the reader sees them without scrolling.
4. **A `DataTable`** of the things being watched, worst first (`sortBy`), with `Status`
   for their state, `search` and `filters` once there are more than a dozen rows, and a
   `Source` link to each one's ticket, log or record.

Every control changes what's shown: a period filter changes the chart and the figures
together.

### The example

The nightly data jobs: what failed or ran late, failures over time, how last night's
jobs went, when they ran, and every job.

```tsx
import { useState } from "react";
import { usePageData } from "hitokoma";
import {
  Breakdown, DataTable, Grid, Headline, Page, Schedule, Section, Source, Stats, Status, Trend,
} from "hitokoma/blocks";

type Job = {
  name: string;
  owner: string;
  status: "ok" | "late" | "failed";
  minutes_late: number;
  started: string;
  ended: string;
  log_url: string;
};
type Data = {
  headline: string;
  night: { from: string; to: string };
  jobs: Job[];
  failures_by_day: { day: string; failures: number }[];
};

const tone = { ok: "positive", late: "warning", failed: "negative" } as const;
const word = { ok: "On time", late: "Late", failed: "Failed" } as const;
const barTone = { ok: "neutral", late: "warning", failed: "negative" } as const;

export default function NightlyJobs() {
  const data = usePageData<Data>();
  const [days, setDays] = useState("14");
  const recent = data.failures_by_day.slice(-Number(days));
  const count = (status: Job["status"]) => data.jobs.filter((j) => j.status === status).length;
  const failures = recent.reduce((sum, d) => sum + d.failures, 0);
  const worst = [...data.jobs].sort((a, b) => b.minutes_late - a.minutes_late)[0];
  const owners = [...new Set(data.jobs.map((j) => j.owner))];
  const night = new Intl.DateTimeFormat("en", { month: "short", day: "numeric", timeZone: "UTC" })
    .format(new Date(data.night.from));

  return (
    <Page accent="teal">
      <Headline
        eyebrow={`Nightly data jobs · the night of ${night}`}
        title={data.headline}
        actions={
          <select className="hk-select" aria-label="Period" value={days} onChange={(e) => setDays(e.target.value)}>
            <option value="7">Last 7 days</option>
            <option value="14">Last 14 days</option>
            <option value="30">Last 30 days</option>
          </select>
        }
      />

      <Stats
        lead
        items={[
          { label: `Failures, last ${days} days`, value: failures },
          {
            label: "Longest overrun, last night",
            value: worst && worst.minutes_late > 0 ? `${worst.minutes_late} min` : "none",
            detail: worst && worst.minutes_late > 0 ? worst.name : undefined,
          },
        ]}
      />

      <Grid columns="2:1">
        <Section title="Failures per night" meta={`Last ${days} nights`}>
          <Trend
            data={recent}
            x="day"
            y="failures"
            kind="bar"
            highlight={(d) => d.failures > 0}
            note={`${recent.filter((d) => d.failures > 0).length} of the last ${days} nights had a failure.`}
          />
        </Section>
        <Section title="How last night went">
          <Breakdown
            total={`${data.jobs.length} jobs`}
            items={[
              { label: "On time", value: count("ok"), tone: tone.ok },
              { label: "Late", value: count("late"), tone: tone.late },
              { label: "Failed", value: count("failed"), tone: tone.failed },
            ]}
          />
        </Section>
      </Grid>

      <Section title="Last night's runs" meta="UTC">
        <Schedule
          from={data.night.from}
          to={data.night.to}
          timeZone="UTC"
          lanes={owners.map((o) => ({ key: o, label: o }))}
          items={data.jobs.map((j) => ({
            lane: j.owner, start: j.started, end: j.ended, label: j.name, tone: barTone[j.status],
          }))}
        />
      </Section>

      <Section title="Every job" lead="Worst first. Each links to its last run's log.">
        <DataTable
          rows={data.jobs}
          rowKey="name"
          sortBy={{ key: "minutes_late", desc: true }}
          search={["name", "owner"]}
          filters={["status", "owner"]}
          columns={[
            { key: "name", label: "Job" },
            {
              key: "status",
              label: "Status",
              format: (s) => <Status tone={tone[s as Job["status"]]}>{word[s as Job["status"]]}</Status>,
            },
            { key: "owner", label: "Owner" },
            { key: "minutes_late", label: "Minutes late" },
            { key: "log_url", label: "Log", format: (url) => <Source url={String(url)}>Last run</Source> },
          ]}
        />
      </Section>
    </Page>
  );
}
```

Its `sample_data` starts like this; every time carries its zone:

```json
{
  "headline": "1 of 3 nightly jobs failed and 1 ran late",
  "night": { "from": "2026-11-17T22:00:00Z", "to": "2026-11-18T06:00:00Z" },
  "jobs": [
    { "name": "orders_to_warehouse", "owner": "Data platform", "status": "failed", "minutes_late": 95, "started": "2026-11-17T23:40:00Z", "ended": "2026-11-18T02:15:00Z", "log_url": "https://ci.example.com/runs/88213" },
    { "name": "refresh_forecasts", "owner": "Finance", "status": "late", "minutes_late": 40, "started": "2026-11-18T01:10:00Z", "ended": "2026-11-18T03:40:00Z", "log_url": "https://ci.example.com/runs/88220" },
    { "name": "daily_signups", "owner": "Growth", "status": "ok", "minutes_late": 0, "started": "2026-11-18T00:05:00Z", "ended": "2026-11-18T00:35:00Z", "log_url": "https://ci.example.com/runs/88217" }
  ],
  "failures_by_day": [
    { "day": "Nov 5", "failures": 0 }, { "day": "Nov 6", "failures": 2 }, { "day": "Nov 7", "failures": 0 },
    { "day": "Nov 8", "failures": 1 }, { "day": "Nov 9", "failures": 0 }, { "day": "Nov 10", "failures": 0 },
    { "day": "Nov 11", "failures": 3 }, { "day": "Nov 12", "failures": 1 }, { "day": "Nov 13", "failures": 0 },
    { "day": "Nov 14", "failures": 0 }, { "day": "Nov 15", "failures": 1 }, { "day": "Nov 16", "failures": 0 },
    { "day": "Nov 17", "failures": 2 }, { "day": "Nov 18", "failures": 2 }
  ]
}
```
