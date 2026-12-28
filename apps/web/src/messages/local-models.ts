function fileSizeLimit(mb: number) {
  return mb >= 1000 ? `${mb / 1000} GB` : `${mb} MB`;
}

export function modelFileSize(mb: number) {
  if (mb >= 1000) return `${(mb / 1000).toFixed(2)} GB`;
  return mb < 1 ? `${Math.round(mb * 1000)} KB` : `${mb.toFixed(1)} MB`;
}

export const localModelsCopy = {
  navigation: "On this Mac",
  eyebrow: "Small models, useful jobs",
  title: "What would you like to do locally?",
  catalogSummary: (models: number, tasks: number, maxWeightMB: number) => `${models} models · ${tasks} tasks · Model downloads up to ${fileSizeLimit(maxWeightMB)}`,
  description: "Find a useful job for a small model: search documents, translate, read images, work with audio, and more.",
  discoveryTitle: "Choose a task, then a model",
  discoveryNotice: "Explore-only entries link to source files and require separate integration. They do not run in Cove yet.",
  readyTitle: "Ready to use in Cove",
  readyDescription: "Download here, then use directly in your workflow.",
  exploreTitle: "Explore other models",
  noReady: "No integrated model matches these filters yet.",
  seeReady: "See available models",
  search: "Search local model catalog",
  searchPlaceholder: "Search models or tasks",
  purpose: "Task",
  purposes: { all: "All uses", search: "Find documents", rerank: "Improve search", voice: "Transcribe speech", speak: "Speak text", write: "Write offline", code: "Work with code", translate: "Translate", ocr: "Read image text", vision: "Work with images", image_generation: "Generate images", background_removal: "Remove backgrounds", classify: "Classify text", audio: "Prepare audio" },
  size: "Model file size",
  sizeLimit: (mb: number) => `Up to ${fileSizeLimit(mb)}`,
  memory: "Mac memory",
  anyMemory: "Any memory",
  memoryHint: "Choose your Mac’s total memory to see models with that recommendation or lower. Estimates assume one model running at a time.",
  language: "Language",
  languages: { all: "All languages", zh: "Chinese", en: "English", ja: "Japanese", multilingual: "Multilingual", independent: "Language-independent" },
  availability: "Cove integration",
  availabilities: { all: "All models", ready: "Available in Cove", explore: "Explore only" },
  readyHint: "Install and run inside Cove",
  exploreHint: "Requires separate integration; not runnable in Cove yet",
  reset: "Reset filters",
  empty: "No models match these filters.",
  emptyHint: "Try a different task, a higher memory or file size limit, or fewer search words.",
  details: "Files and requirements",
  files: "View files",
  model: "About this model",
  limitation: "Keep in mind",
  source: "File source",
  license: "Model license",
  revision: "Source revision",
  runtime: "Runtime",
  sourcesTitle: "Where do the files come from?",
  sourcesDescription: "Entries link to publisher repositories, documented community conversions, or the maintainer's own download page. Files and requirements identifies the selected artifacts, source revision where available, model license, and required runtime.",
  alternativeSource: "ModelScope is another model hub. Check the publisher, revision, format, and license for each model; listings are not interchangeable mirrors.",
  sourceLink: "Explore ModelScope",
  sizeNotice: "Sizes cover the listed model files, voice vectors, or compressed model bundle. Supporting tokenizers, dictionaries, runtimes, and expanded archives may need more space. Working memory is separate and varies by task and context.",
  privacyNotice: "Browsing and filtering this catalog stays local. Opening a source link contacts that website. Using a local tool with a remote chat model can still send its selected results to that Provider.",
  reviewed: "Source metadata checked",
} as const;
