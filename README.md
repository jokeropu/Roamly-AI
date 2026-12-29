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

You can sign up with a made-up email, or use **Sign in without a password**, which only a local copy has. A local copy
sends no emails: open `http://localhost:8080/api/dev/mail?to=<address>` to read them.

When the plan is ready, ask for a change such as "make it 4 days" or approve it. Every version is kept, and you can
go back to an earlier one. Approving books nothing.

The default mode uses **invented sample data and fixed rules instead of a language model**. Plans made this way
carry a warning.

## Use real data

Edit `.env`, then run `docker compose up --build` again.

| Setting | What it turns on |
| --- | --- |
| `MODEL_PROVIDER=google` and `GOOGLE_API_KEY` | Gemini as the agents' model |
| `MODEL_PROVIDER=groq` and `GROQ_API_KEY` | GPT-OSS on Groq as the agents' model |
| `TRAVEL_DATA_MODE=live` | Real weather (Open-Meteo, or NASA when that is over its limit), exchange rates (Frankfurter), and the best-known sights and museums (Wikidata) |
| `SERPAPI_API_KEY` | Real flight prices, in live mode |
| `GEOAPIFY_API_KEY` | Restaurants, shops, parks and smaller sights, in live mode. Also finds cities that Open-Meteo does not know |
| `TAVILY_API_KEY` | Web advice, in live mode |
| `NUITEE_API_KEY` | Hotels, in live mode. Sandbox keys return test hotels, and the plan says so |
| `FALLBACK_PROVIDER` | The backup for when the main model is busy. With Gemini it is a lighter Gemini model on the same key, unless you set `groq` (with its key) or `none`. The free plan allowed only 20 requests a day for the main Gemini model in December 2026, which is two or three trips, so keep a backup |

`RUNS_PER_USER_PER_DAY`, `RUNS_PER_UNCONFIRMED_USER_PER_DAY`, `MODEL_CALLS_PER_USER_PER_DAY` and `MODEL_CALLS_PER_DAY` limit use over 24 hours. The last
one covers all users together, so set it to suit your model key's allowance.

Google may use free-tier content to improve its products, so do not enter personal details with a free key.

## Put it on Render for free

`Dockerfile.render` packs all of Roamly into one container, which fits Render's free plan. The database is on Neon, because
Render deletes free databases after about a month. The site sleeps after 15 minutes without visitors, and the next
visitor waits about a minute. As soon as the container runs, a page says that Roamly is waking up, and opens the site by itself.

During the hours in `KEEP_AWAKE` (`Mon-Sat 10-20 Asia/Kolkata` unless you set it under **Environment**) the site visits
itself every 10 minutes, so it does not fall asleep, and `.github/workflows/wake.yml` wakes it in the morning. That takes about 270
of the 750 free hours a month that Render shares between all your free sites. `always` and `off` work too. After 5 minutes
without visitors (`REST_AFTER_MINUTES`) Roamly leaves the database alone, so that Neon's free compute hours last.

1. At [neon.com](https://neon.com), create a project with **Postgres 17** in the **Singapore** region. Press **Connect**, turn **Connection pooling** off, and copy the address. It holds a password, so keep it private.
2. In the [Google Cloud console](https://console.cloud.google.com/auth/clients), create an OAuth client of the type "Web application". Under **Audience**, press **Publish app**. Otherwise only the test users you list can sign in with Google. Google is optional, because people can also sign up with an email. The client gets its address in step 4.
3. At [render.com](https://render.com), choose **New > Blueprint** and pick this repository. Paste the Neon address, your Gemini key, and the Google client ID and secret when Render asks for them.
4. When the service has an address, such as `https://roamly-abcd.onrender.com`, add `https://roamly-abcd.onrender.com/api/auth/google/callback` to the client's **Authorized redirect URIs** in Google.

Travel data starts in sample mode. For real data, set `TRAVEL_DATA_MODE=live` and the travel keys under **Environment** in Render. Set `GUEST_NATIONALITY` there too, such as `IN`, because some hotel prices depend on it.
Neon's free plan keeps only a short history, so save a copy of anything important with `pg_dump`.

### Emails

People can sign up with an email and password without any mail service, but then nobody can confirm an address or reset
a forgotten password. Render's free plan blocks the ports of ordinary mail, so Roamly sends through [Brevo](https://www.brevo.com),
which allows 300 emails a day for free and needs no domain of your own.

1. In Brevo, add your address under **Senders** and enter the code that it sends you.
2. Create an API key under **SMTP & API**. If **Security > Authorized IPs** blocks unknown addresses, turn that off for API keys, because Render's address changes.
3. In Render, under **Environment**, add `BREVO_API_KEY` and `MAIL_FROM` (the address from step 1).

With a free address such as Gmail, Brevo sends from a substitute address of its own, and some mail lands in spam.

## Put it on a server

You need a Linux server with Docker, at least 2 GB of memory, ports 80 and 443 open, and a domain name that points to it.

1. Run `scripts/setup.sh`. In `.env`, set `DOMAIN=trips.example.com`, plus the model and travel keys you use. For emails, set `BREVO_API_KEY` and `MAIL_FROM` as described above. For Google sign-in, set `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET`, and register `https://<DOMAIN>/api/auth/google/callback` in the Google console as the return address.
2. Start it. Caddy gets the https certificate by itself.

   ```sh
   docker compose -f compose.yaml -f compose.prod.yaml up --build --detach
   ```

The `backup` service saves the whole database to `backups/` once a day and keeps 14 days, or `BACKUP_KEEP_DAYS`. Copy that
folder to another machine too, because a copy on the same server is lost with it. The files hold personal data, and a
deleted trip stays in them until they expire.

To go back to a saved copy, which replaces all current data:

```sh
scripts/restore.sh backups/roamly-20270101-030000.dump
```

## See what is slow

Every service can report how long each step takes: the request, the wait in the queue, each agent, each model call and
each search. To see it on your computer:

```sh
docker compose -f compose.yaml -f compose.trace.yaml up --build
```

Plan a trip, then open <http://localhost:16686>, choose the service `api` and press **Find Traces**. The `trace_id` in a
log line finds the same trace. Traces hold names, ids and numbers, and no request text, emails or keys.

A public server sends traces to any OpenTelemetry service when you set `OTEL_EXPORTER_OTLP_ENDPOINT` and
`OTEL_EXPORTER_OTLP_HEADERS`. Without them, tracing is off.

The load test lets many people sign up, plan a trip and change it at once, on a local copy with sample data:

```sh
cd backend && go run ./cmd/loadtest -people 50
```

In December 2026, 200 people on a 4-core computer finished with no failures, and half of the plans took under 17
seconds, mostly waiting for one of the 4 workers (`RUN_WORKERS`). Inside Render's free limits (a tenth of a core, 512 MB)
20 people also finished with no failures, but signing up took 9 seconds and planning half a minute, so free hosting suits a demo.
Sample mode skips the language model, and a real plan takes about a minute, so 2 workers make about 2 plans a minute.

## How it fits together

| Folder | What it is |
| --- | --- |
| `backend/cmd/api` | Browser API, sign-in, job queue, live events, and the built web app |
| `backend/cmd/tools` | Private MCP server that holds the travel keys, cache and quotas |
| `agents` | LangGraph workflow: intake, supervisor, four specialists, itinerary, cost checks, reviewer, and changes to a plan |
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

### Accounts

A person signs in with a password, with Google, or with both on one account. Passwords are kept as Argon2id hashes, and
sessions and emailed links as SHA-256 hashes. Failed log-ins are counted for each address and network, so guessing is
slow. Until an email is confirmed, the account gets 3 plans a day. If somebody signs in with Google and an unconfirmed
password account has the same email, that password and its sessions stop working, because someone else may have made it.
Deleting an account deletes its trips, plans, preferences and links.

### Changes and approval

A change starts a new run from the saved results of the version it changes. Only the specialists it affects search
again, and code compares the two plans to list what is different. The earlier version is never altered, so a change
that fails or is stopped leaves the traveller where they were. A decision names one exact version.

### Preferences, sharing and export

Saved preferences fill gaps in a new request, and the plan says when they were used. The request itself wins.

A share link shows one version, chosen by its owner, to anyone who has the link. It leaves out the request, budget,
needs, changes and reviewer notes. Stopping it ends the link for good.

The calendar file uses the local time of each place. For a PDF, use "Print or save as PDF" and choose PDF as the
printer. The map appears when a plan has places with known positions, which needs live mode.
Map images come from OpenStreetMap, whose servers then see the visitor's address and the area shown. Its
[policy](https://operations.osmfoundation.org/policies/tiles/) allows light use only, so set `MAP_TILE_URL` to a paid
provider for a busy site, or to `off`.

### Safety checks

- Invisible characters are removed from what people type and from search results.
- Messages with an email address or a payment card number are turned away before they are saved.
- Requests that are not about planning a trip are refused.
- Web pages that try to give orders to a model are dropped.
- Links, contact details and prices that a model writes itself are sent back, and removed if they remain.
- Each run and each user has a limit on model calls. Failed runs count too.

These checks lower the risk of prompt attacks but cannot rule them out. Nothing in Roamly can pay or book.

## Score the plans

Roamly comes with 30 test requests, such as a missing date, a wheelchair user, or a request in Bangla. This plans each one and checks the result in code:

```sh
docker compose exec agents /app/.venv/bin/python -m roamly_agents.evaluate --limit 5
```

It uses your model and travel data settings, so it counts towards your daily limits. All 30 can take about 250 model calls. Add `--only wheelchair` to run one, or drop `--limit` to run them all. In sample mode it runs the 16 requests that need no model, and CI does this on every change.

## Develop

```sh
# Go, with a PostgreSQL database for the API tests
cd backend && TEST_DATABASE_URL=postgres://user:password@localhost:5432/roamly_test go test -race ./...

# The free travel services for 50 cities, over the internet. Takes about 8 minutes
cd backend && go test -tags live -run LiveCities -v ./internal/travel

# Python
cd agents && uv sync && uv run pytest && uv run ruff check . && uv run mypy roamly_agents

# Web, with Roamly running in Docker
cd web && npm ci && npm run dev
npm run test:e2e
```
