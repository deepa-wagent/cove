# Select the Chat Surface language

This supersedes the English-only Chat Surface rule in [ADR 0018](0018-establish-cove-project-conventions.md).
English remains the source and fallback language. The shared Chat and Settings
messages also have bundled Simplified Chinese and Japanese translations.
Specialized tools without translations continue to display English.

General settings save the existing locale preference independently of unsaved
chat defaults. Follow system uses the browser language, including changes
while the workspace is open. Language changes affect presentation only.
They do not rewrite messages, prompts, saved answers or Provider requests.
