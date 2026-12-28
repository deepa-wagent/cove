# Add larger abliterated chat models

Accepted on 2026-12-28.

This extends [independent local chat targets](0054-add-qwen3-abliterated-local-chat.md)
and supersedes the 2.5 GB Discover ceiling in [ADR 0080](0080-add-local-image-generation-and-vision.md).

## Decision

Offer four experimental Q4_K_M GGUF downloads alongside Qwen3 0.6B.
The [catalog](../local-model-catalog.md) links the model publishers and
the pinned conversions. Each uses one text model and its embedded chat
template with thinking disabled. The Qwen3.5 targets omit the vision
projector. These variants may refuse fewer requests and can give unsafe
or inaccurate answers.

| Target | Bytes | Conversion revision | SHA-256 |
| --- | ---: | --- | --- |
| `qwen3-4b-abliterated-chat` | 2,497,280,544 | `22253b429533b604f50239136fc6b03300bd9ac6` | `004f7b8f59ccd5fa42258c52aa2087b89524cced84e955b9c8b115035ca073b2` |
| `huihui-qwen35-4b-abliterated-chat` | 2,707,514,688 | `9d3aebb998fcf084086a3d1c60c31035fcfbf8e1` | `423f10b6ec2d99c3378143d7cd3b80eb4887b3ed92103103ac59173b404f4f7c` |
| `qwen3-8b-abliterated-chat` | 5,027,784,288 | `0e66e6f836c802246b69941780ec8ef32670dc09` | `361557e69ad101ee22b1baf427283b7ddcf81bc7532b8cee8ac2c6b4d1b81ead` |
| `huihui-qwen35-9b-abliterated-chat` | 5,627,045,248 | `419ca34f424adbd9276c09e0271cb6b718e8da1d` | `ea1858ef4dc4b648b8dbb44612962a0333e945060dd0545ac0f28d7c4416e4b3` |

Discover defaults to 6 GB, adds a 3 GB filter and keeps the smaller
limits. Browsing and searching stay offline. Downloading and selecting
a model remain separate user actions. The 4,096-token context and
1,024-token output limits, single inference lease and saved artifact
provenance continue to apply.

## Downloads and compatibility

The previous 2 GiB single-file check blocked these weights and the
existing Qwen3.5 4B Q3_K_M download. Single GGUFs now share the 8 GiB
per-file limit for direct, pinned artifacts. Archive limits stay unchanged.
Managed downloads over 2 GiB use the existing two-hour deadline for large
models. Smaller downloads retain the ten-minute deadline. An interrupted
download can [resume on retry](0058-improve-local-capability-feedback-and-recovery.md).
Publication still requires the exact byte count and full SHA-256 digest.

Existing IDs, installed files, active selections, the API and the database
format remain compatible. See [native acceptance](../local-inference.md)
for how to exercise a selected target.
