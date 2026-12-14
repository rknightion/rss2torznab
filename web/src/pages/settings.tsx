import { FactStrip } from "@/components/blocks/fact-strip"
import { useApi, type Settings } from "@/lib/api"
import { Cell, DataTable, Failed, Loading, Row, Section } from "@/parts/parts"

export function SettingsPage() {
  const { data, error, reload } = useApi<Settings>("settings")
  if (!data) return error ? <Failed error={error} onRetry={reload} /> : <Loading />
  return (
    <div>
      <Section title="Indexer" aside="Add a Generic Torznab indexer with these values and your API key.">
        <FactStrip
          className="border-y-0 lg:grid lg:grid-cols-3"
          facts={[
            { label: "URL", value: data.indexer.url },
            { label: "API path", value: data.indexer.api_path },
            { label: "Categories", value: data.indexer.categories.join(",") },
            { label: "Version", value: data.version },
            { label: "Commit", value: data.commit.slice(0, 12) },
            { label: "Built", value: data.build_date },
          ]}
        />
      </Section>
      <p className="border-b border-border px-6 py-3 text-sm text-ink-muted">
        Settings are read from the configuration file and the environment. Change them there and restart. Secrets are never shown.
      </p>
      {data.groups.map((g) => (
        <Section key={g.name} title={g.name}>
          <DataTable columns={[{ label: "Setting", width: "w-1/2 sm:w-64" }, { label: "Value" }]} minWidth="min-w-0">
            {g.settings.map((s) => (
              <Row key={s.key}>
                <Cell className="font-mono text-ink-muted wrap-anywhere whitespace-normal">{s.key}</Cell>
                <Cell className="font-mono break-words whitespace-normal">{s.value}</Cell>
              </Row>
            ))}
          </DataTable>
        </Section>
      ))}
    </div>
  )
}
