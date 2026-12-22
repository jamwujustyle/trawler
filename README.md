# trawler

trawler finds remote developer jobs that someone outside the EU and US can
actually take, usually as a contractor, and sends the good ones to Telegram.

Most "Remote – Europe" listings quietly require EU residency or a work
permit. trawler reads the location fields and the posting text, drops those,
and ranks what is left by stack fit, contract terms and how openly the
company hires. It runs on a GitHub Actions schedule, so it needs no server.

## How it works

1. **Collect** postings from public job APIs:
   - boards: [Remotive](https://remotive.com), [Remote OK](https://remoteok.com),
     [Jobicy](https://jobicy.com), [Himalayas](https://himalayas.app) (searched
     for jobs open to your country) and Hacker News "Who is hiring";
   - company boards on Greenhouse, Lever, Ashby, Recruitee and Personio,
     listed in [companies.yaml](companies.yaml).
2. **Skip** postings it has already judged. They are stored in Postgres,
   such as a free [Neon](https://neon.com) project.
3. **Screen** each new posting on its listing alone: role title, remote or
   not, location, age, stated pay and accepted time zones.
4. **Read** the full text of what survives and reject residency clauses such
   as "must be based in the US" or "right to work in the UK". Then score
   stack keywords, contract or part-time terms, worldwide hiring and async
   work.
5. **Send** the best matches to Telegram, at most a few per run and two per
   company. Reposts of the same role are sent once. Each message has
   *Applied*, *Not for me* and *Wrong match* buttons. The next run records
   your choice, so you can see where the rules go wrong.

Every message links to the original posting and names the board it came
from, as the boards' API terms ask.

## Setup

You need a GitHub account, a Telegram account and a free Postgres database.

1. **Database.** Create a free project on [Neon](https://neon.com) and copy
   its connection string (the direct one, not the pooled one).
2. **Telegram bot.** Message [@BotFather](https://t.me/BotFather), send
   `/newbot` and copy the token. Then send any message to your new bot and
   find your chat ID:
   ```sh
   TELEGRAM_BOT_TOKEN=... make chat-id
   ```
3. **Profile.** Copy `profile.example.yaml` to `profile.yaml` and set your
   country, time zone, stack keywords and pay floor. `profile.yaml` is
   ignored by Git. Check what it would match before going live:
   ```sh
   make preview          # matches only
   make rejects          # matches plus every rejection and its reason
   ```
4. **Secrets.** Add them to your fork or copy of this repository:
   ```sh
   gh secret set DATABASE_URL
   gh secret set TELEGRAM_BOT_TOKEN
   gh secret set TELEGRAM_CHAT_ID
   gh secret set TRAWLER_PROFILE < profile.yaml
   ```
   Without `TRAWLER_PROFILE`, runs use `profile.example.yaml`.
5. **Run.** Start the *trawl* workflow from the Actions tab or with
   `gh workflow run trawl.yml`. It then runs every three hours. The first
   run sends a short summary, then up to `max_messages_per_run` matches. The
   rest arrive over the following runs.

The Makefile runs Go in Docker. With Go 1.27 installed you can use
`go run ./cmd/trawler preview` and `go test ./...` directly.

## Tuning

- Work from `make rejects`. Every rejection shows its reason: `title: …`,
  `location: …`, `says: …` with the quoted sentence, `score …`, and so on.
- `keywords` sets your stack. A keyword found in the title scores 3, one
  found in the text scores 1.
- `exclude_titles` drops roles by title, and `role_titles` must match for a
  posting to be considered at all.
- `home_terms`, `worldwide_terms` and `region_terms` decide how locations are
  read. Region-scoped postings (Europe, EMEA) are kept but labelled, because
  some of them hire only residents.
- When the profile changes, postings rejected under the old profile are
  judged again. Postings that matched or were sent stay as they are.

To add a company, find its job page, recognise the ATS from the URL and add
a line to [companies.yaml](companies.yaml).

## Privacy on a public repository

Actions logs of a public repository are public. trawler logs only counts and
source names: no postings, no profile values and no database host. Run
locally with `TRAWLER_VERBOSE=1` to see full connection errors. Your profile,
database and Telegram details live in repository secrets, and the database
keeps titles and links, not full posting text.

## Limits

- Rules catch most residency clauses, not all. The *Wrong match* button
  shows where they fail.
- Remotive delays its feed by 24 hours and asks for at most four calls a
  day, so trawler fetches it every six hours.
- GitHub may start scheduled runs late at busy times.
