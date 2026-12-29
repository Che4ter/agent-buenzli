---
name: find-faults
description: Use when the user asks to look for bugs in an area of the project, when an area keeps producing small bugs, or when many single bug fixes did not make an area calmer. Not for the review of one change, a security review, or a judgement on the quality of a whole project.
---

# Find faults in one area, and what causes them

A fresh reader looks for one thing only: what a user can meet today that is wrong. Then the faults are used as evidence for the question that matters more: which decision in the structure let them happen. The result is a list of causes, each proven by its faults, and the faults that stand alone. Nothing is changed.

## 1. Frame

Write these down; ask the user only for what the project does not answer.

- **Area:** the folders and files, code on every side of it (screen, logic, storage, scripts of the page). The brief below, still without its words about a person who may not see something, was tried on areas of 20,000 to 35,000 lines; split a larger one.
- **User:** who meets the fault: a person at the screen, the caller of a command, a client of an API or a library.
- **State:** the commit that is read.
- **Wanted:** where the project says what it wants (decisions, designs, specs, conventions).

## 2. Search

Give a fresh subagent this brief, with the four slots filled and nothing added. No criteria, no list of suspicions, no hint of what you expect: a reader who is told where to look looks there.

> Review `<area>` at `<commit>` (history: `git log`, `show`, `blame`). Find faults that `<user>` can meet today: something wrong shown, something lost, something shown to a person who may not see it, something that does not work or says something untrue. Not style, not structure, not missing tests, and no security review beyond that.
>
> Look yourself before you report: open the code on both sides of each fault (what the user does, what happens then), and drop what does not hold. A difference that a decision or a design in `<wanted>` asks for is no fault.
>
> Per fault: a title; what the user does and what then happens; the places in the code; how sure you are and what would refute it. As many as hold, sorted by weight for the user. Change nothing.

For an area that matters, start a second subagent with the same brief at the same time and do not tell it about the first: two readers of one area name partly different faults. Put the lists together; one cause and one effect is one fault.

Where no fault is known yet and the area has many limits, deadlines or conditions, let another fresh subagent answer this question alone, with the area and the commit named before it:

> Which limit, deadline or condition of the domain is written in more than one place, and do the places still agree? Search for them; give file and line, the difference, and what a user would see.

## 3. Causes

Now read the whole list as evidence. For each fault ask: **if only this place is repaired, can the next change to this area make the same mistake again?** Where the answer is yes, the cause is still there. Open the places of the faults that seem to share it, and write one block per cause:

- **Missing decision:** one sentence about the structure: which state has no owner, which rule is decided in several places, which copy is kept right by hand, which two mechanisms do one job. A topic ("form handling", "error messages") is no cause.
- **Faults it explains:** their titles, and for each the step at which the missing decision lets it happen.
- **Places that decide it today:** all of them, counted, with the command that finds them; also those without a known fault.
- **What would make these faults impossible:** the one place or owner, in two or three sentences, and which of the faults would remain.
- **Against it:** what you looked up to refute the cause, and what it showed.

A cause needs at least two faults from different places that it really explains. A fault that fits nowhere stands alone; "no common cause" is a good result.

## 4. Hand over

In this order: the causes, the one that explains the most weight first; the faults that stand alone, by weight; what a design or decision can be read as allowing, as questions to the owner; what was not read. Say for each fault whether it was read in the code or seen failing. End with this sentence: "This is what was found; it does not say that the rest is fine."

Then ask the owner which causes and which single faults are to be repaired. A yes starts the project's normal way: a cause goes through a design first, with a failing test for each of its faults written before the structure changes; a single fault starts with its failing test. Before the yes: no edit, no commit, no issue, no message to anybody outside the session.
