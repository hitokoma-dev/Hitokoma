// The demo's page, as a model writes it when asked for a page of open incidents with the
// SEV1 ones in a section of their own: the headline the agent's code sends (how many are
// open, how many SEV1, and the oldest), how many opened and were resolved in the last two
// weeks, how many were open day by day and how they split by severity, how many are
// acknowledged, the SEV1 incidents, then the others. Each incident links to its ticket
// and has a button to acknowledge it, or says it has been.
//
// write_ready_page.py sends it to the hub, for trying the demo without a model key.
import { usePageData } from "hitokoma";
import {
  AnswerButton,
  Breakdown,
  type DataColumn,
  DataTable,
  Empty,
  Grid,
  Headline,
  Meter,
  Page,
  Section,
  Source,
  Stats,
  Status,
  Trend,
} from "hitokoma/blocks";

type Incident = {
  id: string;
  title: string;
  severity: "SEV1" | "SEV2" | "SEV3";
  open_minutes: number;
  ticket_url: string;
  acknowledged?: boolean;
};

// One day of the last two weeks: how many incidents opened, how many were resolved, and
// how many were open at its end.
type Day = { day: string; opened: number; resolved: number; open: number };

const tone = { SEV1: "negative", SEV2: "warning", SEV3: "neutral" } as const;

// "42 min", "5 h", "3 h 10 min", "1 d 4 h": the two largest units, leaving out a zero.
const age = (m: number) => {
  const days = Math.floor(m / (24 * 60));
  const hours = Math.floor((m % (24 * 60)) / 60);
  const minutes = m % 60;
  if (days > 0) return hours > 0 ? `${days} d ${hours} h` : `${days} d`;
  if (hours > 0) return minutes > 0 ? `${hours} h ${minutes} min` : `${hours} h`;
  return `${minutes} min`;
};

const columns: DataColumn<Incident>[] = [
  { key: "title", label: "Incident" },
  {
    key: "severity",
    label: "Severity",
    order: ["SEV1", "SEV2", "SEV3"],
    format: (s) => <Status tone={tone[s as Incident["severity"]]}>{String(s)}</Status>,
  },
  { key: "open_minutes", label: "Open for", format: (m) => age(Number(m)) },
  {
    key: "ticket_url",
    label: "Ticket",
    format: (url, i) => <Source url={String(url)}>{i.id}</Source>,
  },
  {
    key: "acknowledged",
    label: "Acknowledged",
    format: (done, i) =>
      done ? (
        <Status tone="positive">Acknowledged</Status>
      ) : (
        <AnswerButton action="acknowledge" item={i.id}>
          Acknowledge {i.id}
        </AnswerButton>
      ),
  },
];

export default function OpenIncidents() {
  const { headline, incidents, by_day } = usePageData<{
    headline: string;
    incidents: Incident[];
    by_day: Day[];
  }>();
  const sev1 = incidents.filter((i) => i.severity === "SEV1");
  const rest = incidents.filter((i) => i.severity !== "SEV1");
  const waiting = incidents.filter((i) => !i.acknowledged).length;
  const count = (s: Incident["severity"]) => incidents.filter((i) => i.severity === s).length;
  const total = (of: "opened" | "resolved") => by_day.reduce((sum, d) => sum + d[of], 0);
  const peak = by_day.reduce((most, d) => (d.open > most.open ? d : most), by_day[0]);
  const days = `last ${by_day.length} days`;

  return (
    <Page accent="teal">
      <Headline eyebrow="Open incidents · on call" title={headline} />

      <Stats
        items={[
          { label: `Opened, ${days}`, value: total("opened"), spark: by_day.map((d) => d.opened) },
          {
            label: `Resolved, ${days}`,
            value: total("resolved"),
            spark: by_day.map((d) => d.resolved),
          },
        ]}
      />

      <Grid columns="2:1">
        <Section title="Open at the end of each day" meta={`The ${days}`}>
          <Trend
            data={by_day}
            x="day"
            y="open"
            kind="area"
            note={peak && `The most at the end of a day was ${peak.open}, on ${peak.day}.`}
          />
        </Section>
        <Section title="By severity">
          <Breakdown
            total={`${incidents.length} open`}
            items={[
              { label: "SEV1", value: count("SEV1"), tone: tone.SEV1 },
              { label: "SEV2", value: count("SEV2"), tone: tone.SEV2 },
              { label: "SEV3", value: count("SEV3"), tone: tone.SEV3 },
            ]}
          />
        </Section>
      </Grid>

      <Section title="Who owns them">
        <Meter
          label="Acknowledged"
          value={incidents.length - waiting}
          max={incidents.length}
          detail={waiting > 0 ? `${waiting} still need an owner` : "Every incident has an owner"}
        />
      </Section>

      <Section title="SEV1" lead="The longest open first.">
        {sev1.length > 0 ? (
          <DataTable
            rows={sev1}
            rowKey="id"
            columns={columns}
            sortBy={{ key: "open_minutes", desc: true }}
          />
        ) : (
          <Empty>No SEV1 incident is open.</Empty>
        )}
      </Section>

      {rest.length > 0 && (
        <Section title="The rest" lead="SEV2 before SEV3.">
          <DataTable rows={rest} rowKey="id" columns={columns} sortBy={{ key: "severity" }} />
        </Section>
      )}
    </Page>
  );
}
