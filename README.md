# Roamly AI

Roamly turns a travel request in plain words into a day-by-day plan with flights, a hotel, places, weather and costs.
Go runs the product, and Python with LangGraph runs the agents.

## Run it

You need Docker. No API keys are needed to try it.

On Windows, start Docker Desktop and run this in PowerShell from the project folder:

```powershell
powershell -ExecutionPolicy Bypass -File scripts\setup.ps1
docker compose up --build
```

On macOS or Linux:

```sh
scripts/setup.sh
docker compose up --build
```

Open http://localhost:8080, enter any email and try:

> 3 days in Tokyo from Dhaka starting 2027-04-10

The default mode uses **invented sample data and fixed rules instead of a language model**. Plans made this way
carry a warning.

## Use real data

Edit `.env`, then run `docker compose up --build` again.

| Setting | What it turns on |
| --- | --- |
| `MODEL_PROVIDER=google` and `GOOGLE_API_KEY` | Gemini as the agents' model |
| `MODEL_PROVIDER=groq` and `GROQ_API_KEY` | GPT-OSS on Groq as the agents' model |
| `TRAVEL_DATA_MODE=live` | Real weather from Open-Meteo and exchange rates from Frankfurter |
| `SERPAPI_API_KEY` | Real flight prices, in live mode |
| `GEOAPIFY_API_KEY` | Real places, in live mode |
| `TAVILY_API_KEY` | Web advice, in live mode |
| `NUITEE_API_KEY` | Hotels, in live mode. Sandbox keys return test hotels, and the plan says so |
| `FALLBACK_PROVIDER` | A backup model, `google` or `groq`, for when the main one fails. It needs that provider's key too |

Google may use free-tier content to improve its products, so do not enter personal details with a free key.

For production, set `APP_ENV=production`, `DEV_LOGIN=false`, an `https` `PUBLIC_URL` and the Google sign-in keys.
The sign-in return address to register with Google is `<PUBLIC_URL>/api/auth/google/callback`.

## How it fits together

| Folder | What it is |
| --- | --- |
| `backend/cmd/api` | Browser API, sign-in, job queue, live events, and the built web app |
| `backend/cmd/tools` | Private MCP server that holds the travel keys, cache and quotas |
| `agents` | LangGraph workflow: intake, supervisor, four specialists, itinerary, cost checks, reviewer |
| `web` | React app |
| `db` | First-time database setup |

1. The web app sends a request. Go saves it and queues a job.
2. A Go worker calls the agent service, which streams events back.
3. Go saves each numbered event and sends it to the browser, so a reload can catch up.
4. If details are missing, the run pauses until the traveller answers.
5. If a service stops, the job is retried and LangGraph continues from its last saved step.

Models choose searches, write the itinerary and review it. Plain code supplies dates and traveller numbers, checks
every reference, copies prices and names from the search results, and does all the arithmetic. A plan with problems
goes back to the writer at most twice. Anything still open is shown to the traveller.

## Develop

```sh
# Go, with a PostgreSQL database for the API tests
cd backend && TEST_DATABASE_URL=postgres://user:password@localhost:5432/roamly_test go test -race ./...

# Python
cd agents && uv sync && uv run pytest && uv run ruff check . && uv run mypy roamly_agents

# Web, with Roamly running in Docker
cd web && npm ci && npm run dev
npm run test:e2e
```
