import { TextLink } from "@/components/ui/text-link";
import { FrontSelect } from "@/components/ui/front-select";
import { Disclosure, DisclosureTrigger, DisclosureContent } from "@/components/ui/disclosure";
import { useEffect, useState } from "react";
import { ChevronDown, Search, SlidersHorizontal, X } from "lucide-react";
import type { PreparedWebSource } from "@cove/api-contract";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { filterLocalModels, localModelCatalog, localModelCatalogMaxWeightMB, localModelCatalogReviewed, localModelMemoryTiers, localModelPurposes } from "@/lib/local-model-catalog";
import type { LocalModelAvailability, LocalModelLanguage, LocalModelPurpose } from "@/lib/local-model-catalog";
import { localModelsCopy as copy } from "@/messages/local-models";
import { localModelsStyles as styles } from "@/styles/local-models";
import { LocalDocumentsDialog } from "./LocalDocumentsDialog";
import type { LocalModelInventory } from "./LocalModelControl";
import { LocalModelDiscoveryCard } from "./LocalModelDiscoveryCard";
import { LocalFileToolsDialog } from "./LocalFileToolsDialog";
import type { LocalFileSelection } from "@/lib/local-file-tools";

const languages = ["all", "zh", "en", "ja", "multilingual", "independent"] as const;
const availabilities = ["all", "ready", "explore"] as const;
const sizes = [10, 50, 100, 250, 500, 1000, 1500, 2500, 3000, localModelCatalogMaxWeightMB]
  .map(mb => ({ value: String(mb), label: copy.sizeLimit(mb) }));
const memoryLabel = (gb: number) => `${gb} GB${gb === localModelMemoryTiers.at(-1) ? "+" : ""}`;
const memoryOptions = [
  { value: "all", label: copy.anyMemory },
  ...localModelMemoryTiers.map(gb => ({ value: String(gb), label: memoryLabel(gb) })),
];
const initialFilters = {
  query: "",
  purpose: "all" as LocalModelPurpose | "all",
  language: "all" as LocalModelLanguage | "all",
  availability: "all" as LocalModelAvailability | "all",
  maxWeightMB: localModelCatalogMaxWeightMB,
  maxMemoryGB: undefined as number | undefined,
};
const pageSize = 6;

export function LocalModelDiscovery({ inventory, onUseSources, onUseChat, onUseSpeech, request }: {
  inventory?: LocalModelInventory;
  onUseSources?: (sources: PreparedWebSource[]) => boolean;
  onUseChat?: (modelId: string) => Promise<boolean | undefined>;
  onUseSpeech?: (modelId:string)=>void;
  request?: {purpose?:LocalModelPurpose};
}) {
  const [documentModel, setDocumentModel] = useState<string>();
  const [fileTool, setFileTool] = useState<LocalFileSelection>();
  const [filters, setFilters] = useState(initialFilters);
  useEffect(()=>{if(request?.purpose){setFilters({...initialFilters,purpose:request.purpose});setExploreLimit(pageSize);}},[request]);
  const [sort, setSort] = useState("featured");
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [exploreLimit, setExploreLimit] = useState(pageSize);
  const filteredModels = filterLocalModels(filters);
  const models = sort === "size" ? [...filteredModels].sort((a, b) => a.weightMB - b.weightMB || a.name.localeCompare(b.name)) : filteredModels;
  const ready = models.filter(model => model.availability === "ready");
  const explore = models.filter(model => model.availability === "explore");
  const memoryValue = String(filters.maxMemoryGB ?? "all");
  const filterSummary = [
    filters.language !== "all" && copy.languages[filters.language],
    filters.maxWeightMB !== initialFilters.maxWeightMB && copy.sizeLimit(filters.maxWeightMB),
    filters.maxMemoryGB !== undefined && `${memoryLabel(filters.maxMemoryGB)} Mac`,
    sort === "size" && "Smallest files first",
  ].filter(Boolean);
  const additionalFilters = filterSummary.length;
  const activeFilters = Boolean(filters.query || filters.purpose !== "all" || filters.availability !== "all" || additionalFilters);

  function updateFilters(patch: Partial<typeof initialFilters>) {
    setFilters(current => ({ ...current, ...patch }));
    setExploreLimit(pageSize);
  }

  function reset(availability: LocalModelAvailability | "all" = "all") {
    setFilters({ ...initialFilters, availability });
    setSort("featured");
    setExploreLimit(pageSize);
  }

  return (
    <section className={styles.surface} aria-label="Discover local capabilities">
      <header className={styles.hero}>
        {!inventory && <h3 className={styles.title}>{copy.title}</h3>}
        <p className={styles.description}>{copy.catalogSummary(localModelCatalog.length, localModelPurposes.length, localModelCatalogMaxWeightMB)}</p>
      </header>
      <div className={styles.controls}>
        <div className={styles.searchRow}>
        <div className={styles.search}>
          <Search className={styles.searchIcon} aria-hidden="true" />
          <Input type="text" inputMode="search" role="searchbox" autoComplete="off" aria-label={copy.search} placeholder={copy.searchPlaceholder} value={filters.query} onChange={event => updateFilters({ query: event.target.value })} />
          {filters.query && <Button variant="ghost" size="icon-sm" className={styles.clearSearch} aria-label="Clear search" onClick={() => updateFilters({ query: "" })}><X className="size-3.5" aria-hidden="true" /></Button>}
        </div>
          <FrontSelect ariaLabel={copy.purpose} value={filters.purpose} onValueChange={value => updateFilters({ purpose: value as typeof filters.purpose })} options={["all", ...localModelPurposes].map(value => ({value, label:copy.purposes[value as keyof typeof copy.purposes]}))} className={styles.selectTrigger} />
          <Button size="sm" variant="outline" className="h-10" aria-label="Filters" aria-expanded={filtersOpen} aria-controls="local-model-filters" onClick={() => setFiltersOpen(current => !current)}><SlidersHorizontal className="size-3.5" aria-hidden="true" /><span className="max-[440px]:sr-only">Filters</span>{additionalFilters > 0 && <span className={styles.filterCount}>{additionalFilters}</span>}</Button>
        </div>
        <div id="local-model-filters" className="@container/filters" hidden={!filtersOpen}>
        <div className={styles.filters}>
          <FrontSelect label={copy.language} ariaLabel={copy.language} value={filters.language} onValueChange={value => updateFilters({language:value as typeof filters.language})} options={languages.map(value=>({value,label:copy.languages[value]}))} className={styles.selectTrigger} />
          <FrontSelect label={copy.size} ariaLabel={copy.size} value={String(filters.maxWeightMB)} onValueChange={value=>updateFilters({maxWeightMB:Number(value)})} options={sizes} className={styles.selectTrigger} />
          <FrontSelect
            label={copy.memory}
            aria-describedby="local-model-memory-hint"
            value={memoryValue}
            onValueChange={value => updateFilters({ maxMemoryGB: value === "all" ? undefined : Number(value) })}
            options={memoryOptions}
            className={styles.selectTrigger}
          />
          <FrontSelect label="Sort" ariaLabel="Sort models" value={sort} onValueChange={value=>{setSort(value);setExploreLimit(pageSize);}} options={[{value:"featured",label:"Catalog order"},{value:"size",label:"Smallest files first"}]} className={styles.selectTrigger} />
          <p id="local-model-memory-hint" className="col-span-full text-xs leading-relaxed text-muted-foreground">{copy.memoryHint}</p>
        </div>
        </div>
        <div className={styles.integrationRow}>
          <div className={styles.integrationTabs} role="group" aria-label={copy.availability}>
            {availabilities.map(value => <Button key={value} size="sm" variant={filters.availability === value ? "secondary" : "ghost"} aria-label={copy.availabilities[value]} aria-pressed={filters.availability === value} onClick={() => updateFilters({ availability: value })}>
              {copy.availabilities[value]}<span className={styles.filterCount} aria-hidden="true">{filterLocalModels({ ...filters, availability: value }).length}</span>
            </Button>)}
          </div>
          {activeFilters && <Button size="sm" variant="ghost" onClick={() => reset()}>{copy.reset}</Button>}
        </div>
      </div>
      <div className={styles.results}>
        <p role="status">{models.length} of {localModelCatalog.length} models</p>
        {additionalFilters > 0 && !filtersOpen && <span>{filterSummary.join(" · ")}</span>}
      </div>
      {ready.length > 0 && <section aria-labelledby="local-ready-title" className={styles.collection}>
        <div className={styles.collectionHeader}><h4 id="local-ready-title">{copy.readyTitle}<span>{ready.length}</span></h4><p>{copy.readyDescription}</p></div>
        <div className={styles.grid}>{ready.map(model => <LocalModelDiscoveryCard key={model.id} model={model} inventory={inventory} onUseChat={onUseChat} onUseSpeech={onUseSpeech} onUseSearch={setDocumentModel} onUseFile={setFileTool} />)}</div>
      </section>}
      {explore.length > 0 && <section aria-labelledby="local-explore-title" className={styles.collection}>
        <div className={styles.collectionHeader}><h4 id="local-explore-title">{copy.exploreTitle}<span>{explore.length}</span></h4><p>{copy.discoveryNotice}</p></div>
        {!ready.length && filters.availability !== "explore" && <div className={styles.notice}><p>{copy.noReady}</p><Button size="sm" variant="outline" onClick={() => reset("ready")}>{copy.seeReady}</Button></div>}
        <div className={styles.exploreList}>{explore.slice(0, exploreLimit).map(model => <LocalModelDiscoveryCard key={model.id} model={model} />)}</div>
        {explore.length > exploreLimit && <div className={styles.loadMore}><p>Showing {Math.min(exploreLimit, explore.length)} of {explore.length} explore-only models</p><Button variant="outline" size="sm" onClick={() => setExploreLimit(current => current + pageSize)}>Show {Math.min(pageSize, explore.length - exploreLimit)} more models<ChevronDown className="size-3.5" aria-hidden="true" /></Button></div>}
      </section>}
      {!models.length && <div className={styles.empty}><Search className="mx-auto size-6 text-muted-foreground" aria-hidden="true" /><h4>{copy.empty}</h4><p>{copy.emptyHint}</p><Button variant="outline" onClick={() => reset()}>{copy.reset}</Button></div>}
      <Disclosure className={styles.sources}>
        <DisclosureTrigger>{copy.sourcesTitle}</DisclosureTrigger><DisclosureContent>
        <p>{copy.sourcesDescription}</p><p>{copy.alternativeSource} <TextLink href="https://modelscope.cn/models" target="_blank" rel="noopener noreferrer">{copy.sourceLink}</TextLink></p>
        <p>{copy.sizeNotice}</p><p>{copy.privacyNotice}</p>
        <p>{copy.reviewed}: <time dateTime={localModelCatalogReviewed}>{localModelCatalogReviewed}</time>. Performance varies by task, context, and hardware. Explore-only entries have not been tested in Cove.</p>
      </DisclosureContent></Disclosure>
      {documentModel && <LocalDocumentsDialog initialModel={documentModel} onClose={() => setDocumentModel(undefined)} onUseSources={onUseSources} />}
      {fileTool && <LocalFileToolsDialog {...fileTool} onClose={() => setFileTool(undefined)} />}
    </section>
  );
}
