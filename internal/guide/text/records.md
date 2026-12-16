## Style: records

**For a page people work through one item at a time:** accounts to call, findings to
triage, contracts to renew, candidates to review. The reader searches and filters the
list, picks an item, and sees everything about it without leaving the page. A wide
page: a compact headline, then the list with the selected item beside it.

### How a records page is built

1. **`Headline`:** how many items need attention and the most urgent, from
   `data.headline` ("14 findings to triage, 2 of them critical"), with what and when as
   `eyebrow`, and a `Meter` of how many are done as its `aside`.
2. **`Split`** with a **`DataTable`** in the main part and a **`Detail`** as its `aside`:
   - the table: `rowKey` names the field that identifies an item; `sortBy` puts the
     most urgent first; `search` covers names and IDs; `filters` cover the categories
     people narrow by (owner, severity, stage); `order` on a column of ranked labels
     (severity, priority, stage) sorts it by rank, not A to Z; `Status` shows each
     item's state.
   - `selected` and `onSelect` connect the two: keep the selected key in state, find
     the item, and give it to `Detail`.
   - the panel: the item's name as `title`, its key facts as `fields`, longer text as
     children, and a `Source` link to the item in its own system. Its `empty` sentence
     says what to do: "Select a finding to see what it is and how to fix it."
   - when the reader decides something about the item, an `AnswerButton` in the panel
     sends it to the agent ("Mark triaged", with the item's key). Once the data says
     it's done ("Triaged by …"), the panel shows that instead of the button.

Keep the table to the columns people sort and scan by; everything else goes in the panel.

### The example

Security findings to triage: search and filter the list, select one, and read what it
is and how to fix it.

```tsx
import { useState } from "react";
import { usePageData } from "hitokoma";
import { AnswerButton, DataTable, Detail, Headline, Meter, Page, Source, Split, Status } from "hitokoma/blocks";

type Finding = {
  id: string;
  title: string;
  severity: "critical" | "high" | "medium" | "low";
  service: string;
  owner: string;
  age_days: number;
  summary: string;
  fix: string;
  url: string;
  triaged_by?: string;
};
type Data = { headline: string; scanned_at: string; findings: Finding[] };

const tone = { critical: "negative", high: "negative", medium: "warning", low: "neutral" } as const;

export default function Triage() {
  const data = usePageData<Data>();
  const [selected, setSelected] = useState<string | null>(null);
  const finding = data.findings.find((f) => f.id === selected);
  const triaged = data.findings.filter((f) => f.triaged_by).length;

  return (
    <Page accent="teal">
      <Headline
        eyebrow={`Security findings · scanned ${data.scanned_at}`}
        title={data.headline}
        aside={<Meter label="Triaged" value={triaged} max={data.findings.length} />}
      />

      <Split
        aside={
          <Detail
            title={finding?.title}
            subtitle={finding && `${finding.id} · ${finding.service}`}
            fields={
              finding && [
                { label: "Severity", value: <Status tone={tone[finding.severity]}>{finding.severity}</Status> },
                { label: "Owner", value: finding.owner },
                { label: "Open for", value: `${finding.age_days} days` },
                { label: "In the scanner", value: <Source url={finding.url}>{finding.id}</Source> },
              ]
            }
            empty="Select a finding to see what it is and how to fix it."
          >
            {finding && (
              <>
                <p>{finding.summary}</p>
                <p className="mt-3">Fix: {finding.fix}</p>
                {finding.triaged_by ? (
                  <p className="mt-4">Triaged by {finding.triaged_by}</p>
                ) : (
                  <AnswerButton action="triage" item={finding.id} className="mt-4">
                    Mark triaged
                  </AnswerButton>
                )}
              </>
            )}
          </Detail>
        }
      >
        <DataTable
          rows={data.findings}
          rowKey="id"
          selected={selected}
          onSelect={setSelected}
          sortBy={{ key: "age_days", desc: true }}
          search={["title", "id", "service"]}
          filters={["severity", "owner"]}
          columns={[
            { key: "title", label: "Finding" },
            {
              key: "severity",
              label: "Severity",
              order: ["critical", "high", "medium", "low"],
              format: (s) => <Status tone={tone[s as Finding["severity"]]}>{String(s)}</Status>,
            },
            { key: "service", label: "Service" },
            { key: "owner", label: "Owner" },
            { key: "age_days", label: "Days open" },
          ]}
          empty="No findings match."
        />
      </Split>
    </Page>
  );
}
```

Its `sample_data` starts like this:

```json
{
  "headline": "2 findings left to triage, 1 of them critical",
  "scanned_at": "Nov 18",
  "findings": [
    { "id": "SEC-881", "title": "Admin API accepts expired tokens", "severity": "critical", "service": "accounts-api", "owner": "Identity", "age_days": 6, "summary": "Tokens are checked for signature but not expiry, so a leaked token works forever.", "fix": "Check the exp claim in the auth middleware; the patch is in review.", "url": "https://scanner.example.com/findings/SEC-881" },
    { "id": "SEC-874", "title": "Outdated OpenSSL in billing", "severity": "high", "service": "billing", "owner": "Payments", "age_days": 21, "summary": "The billing image pins an OpenSSL with two published flaws.", "fix": "Rebuild on the current base image.", "url": "https://scanner.example.com/findings/SEC-874" },
    { "id": "SEC-866", "title": "Verbose errors on search", "severity": "low", "service": "search", "owner": "Search", "age_days": 44, "summary": "Stack traces reach the browser on a malformed query.", "fix": "Turn off debug errors in production.", "url": "https://scanner.example.com/findings/SEC-866", "triaged_by": "Ana" }
  ]
}
```
