# AI Cost is computed from usage events and public price feeds

The user wants to see how much the LLM costs in reais, today and this month, across all their devices. Until now the app kept only a per-device count of tokens per day, with no split between input and output and no model, which is not enough to price anything.

## Decision

- **Usage events.** Every LLM call appends an event with the model, input and output tokens, what the call was for (Claim extraction, Question generation, Correction, Translation…), and the USD price per token in force at that moment. Since it goes into the event log (ADR 0004), every device sees every other device's usage once the Library syncs.
- **Price at call time.** A call is priced with the last price the app fetched, and that price is stored on the event. If the provider changes its price on the 6th, calls from the 1st to the 5th keep the old price. A call made while no price could be fetched that day is marked as an estimate.
- **Price source: the OpenRouter public model catalog**, one source for every provider, fetched without a key. Google and OpenAI offer no public price API, and the only Google option (Cloud Billing Catalog API) needs a separate key and covers Gemini alone. Local servers such as Ollama cost zero and are not looked up. The catalog's model ids differ from the providers' own (`google/gemini-2.5-flash` vs `gemini-2.5-flash`), so the app maps them. A model missing from the catalog shows "price unavailable" rather than a guess.
- **Exchange rate: the Banco Central PTAX** (Olinda API), official and keyless. Each day's spend is converted at that day's rate. The last rate is cached locally with the time it was fetched, and the UI shows that time. When the rate cannot be fetched, the UI says so and uses the cached rate.
- **When to fetch.** Prices and the exchange rate are fetched in the background when the app starts, and again when the day changes while it is open. Nothing waits on them. Settings shows whether the price source answered, with a retry button.
- **No balance.** Neither Google nor OpenAI exposes the account's remaining credit through a public API, so the app does not show one. When the provider refuses a call for lack of credit (Gemini answers 402), the app tells the user to top up.

## Consequences

- AI Cost is an estimate based on list prices. Provider-specific rules that the catalog does not express (Gemini's higher rate above 200k prompt tokens, cached-token discounts) are ignored. Alexandria's prompts are short, so the gap is small.
- The daily token limit stays per device: usage from another device arrives only when the Library syncs, too late to stop a call.
- The app now depends on two third-party endpoints for this one screen. Both failing only removes the reais figures. Tokens are still counted.
