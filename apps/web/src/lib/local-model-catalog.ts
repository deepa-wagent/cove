import { modelFileSize } from "@/messages/local-models";
import { curatedLocalModels } from "./local-model-catalog-data";
import type { LocalModel, LocalModelAvailability, LocalModelLanguage, LocalModelPurpose } from "./local-model-types";

export type { LocalModel, LocalModelAvailability, LocalModelLanguage, LocalModelPurpose } from "./local-model-types";
export { coveIntentModel } from "./local-model-catalog-data";

export const localModelCatalogReviewed = "2026-12-28";
export const localModelCatalogMaxWeightMB = 6000;
export const localModelCatalog: LocalModel[] = curatedLocalModels;
export const localModelMemoryTiers = [...new Set(localModelCatalog.map(model => model.recommendedMemoryGB))]
  .sort((a, b) => a - b);

// Pixel Party XL can appear in Installed, but its 7.11 GB bundle exceeds the Discover limit.
export const installedOnlyMemoryGB = new Map([["pixel-party-xl", 24]]);

export function modelWeightLabel({ weightMB }: LocalModel) {
  return `~${modelFileSize(weightMB)}`;
}

export const localModelPurposes: LocalModelPurpose[] = ["search", "rerank", "write", "code", "translate", "ocr", "voice", "speak", "audio", "vision", "image_generation", "background_removal", "classify"];

export function filterLocalModels(filters: {
  query: string;
  purpose: LocalModelPurpose | "all";
  language: LocalModelLanguage | "all";
  maxWeightMB: number;
  maxMemoryGB?: number;
  availability?: LocalModelAvailability | "all";
}) {
  const terms = filters.query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  return localModelCatalog.filter(model => {
    const text = [
      model.name, model.publisher, model.purpose, model.benefit, model.example, model.limitation,
      model.setup, model.languageLabel, model.role, model.format, model.runtime, model.license,
      ...model.files, ...(model.keywords ?? []),
    ].join(" ").toLowerCase();
    return (filters.purpose === "all" || model.purpose === filters.purpose)
      && (filters.language === "all" || model.languages.includes(filters.language))
      && (!filters.availability || filters.availability === "all" || model.availability === filters.availability)
      && model.weightMB <= filters.maxWeightMB
      && (filters.maxMemoryGB === undefined || model.recommendedMemoryGB <= filters.maxMemoryGB)
      && terms.every(term => text.includes(term));
  });
}
