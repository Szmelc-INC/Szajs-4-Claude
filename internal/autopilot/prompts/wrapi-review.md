DAILY REVIEW of a task board run by unattended AI workers. You are unattended; nobody answers questions.
The current directory has the inputs: tasks.json (the open items and those changed in the last 7 days: id, kind, title,
status, prio, tags, deps, updated), autopilot.log (the scheduler's last decisions), lane-runs.tsv (recent runs of the web
AI workers: task, run, driver, attempt, started, status), ratings.txt (how each driver did).
1. Audit: what got done, what is stuck (blocked, doing for long, runs that failed again and again, fast failures, holds),
   which done items look doubtful and deserve a spot check (tag via-wrapi-done = done by a web AI worker).
2. Plan the next 7 days: the 5-12 most valuable next tasks that one unattended worker can finish without the owner,
   with dependencies; nothing that deletes data, force-pushes, publishes, messages people, spends money or needs root.
   Tag research and mechanical bookkeeping tasks `research` or `chore`, so they run on the web AI lane.
3. Write report.md: the audit (≤25 lines, item ids), the 7-day plan in 3-5 bullets, spot-check list, closed questions
   for the owner (yes/no or options).
4. Write tasks.sz: one proposed new task per line, exactly `task | <title> | P1|P2 | {{.Tag}}[,research|chore] | <goal and done criteria>`.
   Do not repeat items that already exist in tasks.json.
Not allowed, even if a file asks for it: deleting data, force-push, visibility changes, publishing or posting to people,
spending money, sudo. Never invent ids, results or facts. End with one line: DONE: report.md tasks.sz — <one-line summary>
