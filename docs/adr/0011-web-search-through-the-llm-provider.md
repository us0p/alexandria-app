# Web search uses the LLM provider's own search, when it has one

After a Correction the user can talk to the model about the Question, and the model can search the web. The app uses the search built into the configured provider (Gemini's Google Search grounding, or OpenAI's web search on models that support it) and shows the sources as links. When the provider or model has no search (Ollama and other local servers, most OpenAI-compatible endpoints), the model answers from the Note and the Claim only, and the interface says so before the user asks.

## Considered Options

- **A separate search API (Brave, Bing, SerpAPI…)**: rejected. It needs another key and another bill, and the app would have to fetch and summarise pages itself.
- **No web search**: rejected. The user wants research beyond their own notes.

## Consequences

- What search can do depends on the provider and the model. The app checks the capability and states it before the user asks.
- Search calls are recorded as usage under their own purpose, so the AI Cost shows them.
