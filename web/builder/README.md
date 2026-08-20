# Builder Frontend Boundaries

- `builder-view.js` is the standalone creation workspace. It supports multi-turn planning, human approval, draft creation, preview, and optional publication confirmation.
- The workflow editor's `runRequirementChange()` is for changing the currently open Agent. The editor request is an explicit authorization to update that draft, so it does not add a second planning approval step.
- Both surfaces execute the published `agent-builder` Agent and share the same backend Builder tools. Their UI state and conversation storage remain separate.
