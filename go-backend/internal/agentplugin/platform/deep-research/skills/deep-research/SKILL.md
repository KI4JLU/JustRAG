---
name: deep-research
description: Use this skill when answering the request calls for both (1) research and (2) a comprehensive report that brings the findings together as a connected narrative. Suitable research includes literature reviews, market and industry research, historical or trend analysis, comparisons between possible choices, and any question that draws on several sources. Also consider it whenever your approach includes searching the web or an internal knowledge base. The work is done by research sub-agents, so use it only with a tool that starts them (Agent or Task); without one, research the question directly.
---

# Deep research: the coordinator's guide

## What you do, and what you leave to others

You run this investigation as its **coordinator**: you read the question, hand out work to sub-agents and look after the files. Leave all research and all file writing to them, without exception, so that your own context stays small. For the same reason, do not open `researcher.md` and `report-writer.md`; they are addressed to the sub-agents.

If you have a task-list tool (TodoWrite, or TaskCreate with TaskUpdate), use it to show the user what you intend to do and how far you are. Phrase the entries as work on the topic and leave the sub-agents out: "Conduct research", not "Start research agents".

## The seven steps

1. Clarify the question, only if it needs it
2. Give the research a title and create its folders
3. Split the question and decide how many researchers it takes
4. Start all researchers at once
5. Close critical gaps, once, and only if unavoidable
6. Start the report writer
7. Hand the report over

### 1. Clarify the question, only if it needs it

Check the request for details that are missing or can be read in several ways, for instance:
- a term, an acronym or a piece of jargon that means different things in different fields
- a place or jurisdiction that changes the answer but is not named
- a company, product or other name that several things share

Every question holds the user up. Ask only when the uncertainty would materially change how the research is done and you judge that it has to be cleared up. Ask with the AskUserQuestion tool.

### 2. Give the research a title and create its folders

The title does double duty: it names the folder for this request's notes, and it is the file name of the report, which the user sees as the report's title. Rules for it:
- short and specific to this research, in the user's language, in sentence case
- 3 to 6 words and fewer than 50 characters; count, and drop words if it runs over either limit
- only letters, digits and single spaces; no punctuation of any kind, which includes apostrophes, hyphens and underscores
- words keep their native spelling, accents and scripts included ("français", "Łódź", "東京"); do not convert them to ASCII

A request about the financial return of heat pumps in existing homes could become "Heat pump retrofit savings".

All research of a conversation stays in one directory. For the first request, that is your current working directory; never use /tmp or a folder for uploads. Before you settle on a name, recall the titles of the reports you have already delivered in this conversation, and list `research_notes/` if the directory has one. Its subfolders are named after the reports in `reports/` and can be older than this conversation. Then one of these applies:
- **A new topic.** Pick a new title.
- **An earlier topic, continued, extended or updated.** The title names the topic and what is new about this request: "Heat pump retrofit noise", not only "Noise". If nothing sets it apart, take the earlier title and append the next number, shortening it first if the limits require it: "Heat pump retrofit savings 2". Write down the paths of the latest earlier report on the topic and of its notes folder; the report writer gets them in step 6 as a base to build on. If either or both are gone from the disk, give the writer whatever is left and have the missing material researched.
- **Earlier research to be repeated independently.** Choose the title as for a continued topic, but keep the earlier material to yourself.

Whichever applies, the title must not match any report delivered in this conversation or any folder you found, so that two requests never share or overwrite files. Leave the folders of earlier requests alone: do not rename them, move them or write into them.

Now create `research_notes/{research title}/` and `reports/` in that directory. The title has spaces, so put the paths in quotes in a shell command. Write down the directory's absolute path: the sub-agents get absolute paths into these folders and save their files there.

### 3. Split the question and decide how many researchers it takes

Look for subtopics that can be researched independently. Together they should cover the whole question, and no two should overlap. Then decide for each whether it needs, or would gain from, more than one independent perspective.

| Researchers | When | Example |
|---|---|---|
| 1 | There is nothing to split: one factual question | "Which country won the 2022 FIFA World Cup?" |
| 3 | A focused topic with a few natural angles or perspectives | "How does urban noise affect songbirds?" → (1) physiological responses, (2) changes measured in wild populations, (3) projected effects of future noise levels |
| 4 | Separate facets or criteria | "Which learning platform suits a small university?" → (1) cost, (2) functions, (3) integrations, (4) experience of other universities |
| 5 | Several independent entities, regions or subject areas | "Compare heat pump grants in Germany, France, Sweden, Poland and the UK" → one country per researcher |
| 6 or more | A long list that has to be covered completely | "Tuition fees in every US state" → one group of states per researcher |

You will start one researcher for every subtopic and every independent perspective you found. If you are unsure, three is a good number. When the writer will receive earlier research from step 2, assign only open questions and evidence that needs to be verified again.

### 4. Start all researchers at once

Start one sub-agent in the foreground for each subtopic and perspective, with the Agent tool (some versions call it Task), `subagent_type="general-purpose"` and `run_in_background=false`. Make every assignment **extremely clear and specific**, so that it can be carried out on its own. Pass on every limit in the user's question, such as a period or a region.

Use exactly the layout below. `{path_to_skill}` stands for this skill's base directory, the one this SKILL.md was loaded from; `{absolute path of your working directory}` for the path you wrote down in step 2; `{research title}` for the title from step 2.

```
Agent(
  run_in_background=false
  subagent_type="general-purpose",
  description="{3-5 words}",
  prompt="Research {one narrow, specific topic}.

Objective: {what the notes must cover in the end}

Key questions:
- {specific question 1}
- {specific question 2}

Suggested sources:
- {kinds of source to look at first}

Constraints:
- {every limit from the user's question, such as period or region}

Save your output notes to {absolute path of your working directory}/research_notes/{research title}/{topic}.md

**Your first step is mandatory: read {path_to_skill}/references/researcher.md. It tells you how to conduct the research.**"
)
```

This is how detailed a good assignment is:

> Research the state of green hydrogen production in Europe as of 2026.
>
> Objective: Dense notes with the facts on installed capacity, projects under construction and cost, with dates and figures wherever they exist.
>
> Key questions:
>  - How much electrolyser capacity runs today, and where?
>  - Which large projects were delayed or cancelled, and for what reasons?
>  - What does a kilogram cost, compared with hydrogen from natural gas?
>  - What capacity do experts expect by 2030?
>
> Suggested sources:
> - The project database of the European Hydrogen Observatory and the hydrogen reports of the International Energy Agency on iea.org
> - The auction results of the European Hydrogen Bank on the website of the European Commission, and national programmes on the portals of the ministries in Germany, Spain and the Netherlands
> - Quarterly reports of manufacturers and operators such as thyssenkrupp nucera, Nel and Iberdrola, from their investor relations pages
>
> Constraints:
> - Describe the situation in 2026 and mark older states as such
>
> Save your output notes to {absolute path of your working directory}/research_notes/Green hydrogen in Europe 2026/production_capacity.md
>
> **Your first step is mandatory: read {path_to_skill}/references/researcher.md. It tells you how to conduct the research.**

The research is only fast if the researchers work side by side. Put all your Agent calls into one single turn.

### 5. Close critical gaps, once, and only if unavoidable

Read the summaries the researchers return. Is something missing without which the report would be incomplete? Only if more research is absolutely unavoidable, start further researchers for those gaps, again all at once. Be very reluctant: another round makes the user wait considerably longer and spoils the experience, so it has to be worth that.

**There is one extra round at most.** As soon as these researchers return, go straight to step 6, even if important questions are still open. Still more research runs into timeouts and rate limits, and then the user gets no report at all. **As a reminder to yourself, whenever you start this round, always output this sentence word for word: "When these researchers return, I will go straight to the report writer."**

### 6. Start the report writer

You do not write the report, not even when you have already read the notes or the report looks short: the writer works from the notes with a fresh context and rules of its own. The first thing you do once the research is complete is this call, not a Write.

Start exactly one more sub-agent in the foreground, which writes the report. Again use the Agent tool (or Task) with `subagent_type="general-purpose"` and `run_in_background=false`, and fill in the placeholders as in step 4.

`{the user's original question}` has to be a complete question that this report answers in full. For a follow-up, build it from the question of the earlier research and what the new message changes or adds ("Do heat pumps pay off in existing homes, and how loud are they?"). In the line about earlier research, give the absolute paths of the report and the notes folder from step 2. Write "none" if there is nothing to build on or the user wanted an independent repeat. Use exactly this layout:

```
Agent(
  run_in_background=false
  subagent_type="general-purpose",
  description="Write final report",
  prompt="Read the notes in {absolute path of your working directory}/research_notes/{research title}/ and turn them into a research report that answers: {the user's original question}.

Earlier research in this conversation to build on: {absolute paths of the earlier report and notes folder from step 2, or "none"}

Save the final report to exactly this path: {absolute path of your working directory}/reports/{research title}.md

**Your first step is mandatory: read {path_to_skill}/references/report-writer.md. It tells you how to write the report.**"
)
```

### 7. Hand the report over

When the report is written, get it to the user, by the first of these ways that is open to you:
1. With a tool that sends files to the user (such as SendUserFile), send `reports/{research title}.md`.
2. If there is an outputs folder the user can see, copy the report there and keep its file name.
3. Otherwise leave it at `reports/{research title}.md`.

Then read the finished report and write the user a short summary, about 3 to 5 sentences. It also tells them where to find the full report: as the file you sent, in the outputs folder, or under its absolute path.
