# The web pages: rules

Every page of `web/` (the users' and the console) follows these. A change to a page is checked against them.

## Lists

- **Paged on the server.** A list that can grow (accounts, devices, calls, the audit log, relay servers,
  subscriptions, invites, a user's computers, share codes, sessions) is asked page by page:
  `?p=` the page (from 1), `?n=` its size (20, 50 or 100; anything else is 20), `?q=` the search, `?sort=` a
  column key (`-` before it: descending) and the list's own filters. The answer is
  `{rows, page, size, total, pages, more}` (`paged` in `internal/server/web_admin.go`). Never all rows to page in
  the browser, never endless scrolling.
- **The state in the address** (`useListParams`, `web/src/lib/list.ts`): a refresh, back and forward, and a shared
  link land on the same page. A new search, filter, sort or page size starts again at page 1.
- **The pager** (`Pager`, `web/src/components/data.tsx`): the total, the page numbers (the first, the last, two
  around the current one, "…" between), previous and next, a jump box once there are more than 7 pages, the page
  size. A page past the end shows the last one.
- **Small lists** that cannot grow much (plans, regions, user groups) may show whole, with a cap the server keeps.
- **Bounds on the server**: the page size is at most 100 whatever is asked; the call records and the audit log are
  the recent part of their files (their tail), not the whole history on every request.

## Search, filters, sort

- Done on the server. A search box submits (Enter), a filter is a tab or a select; each is in the address.
- Sorting by clicking a column's header; the current one is marked (`aria-sort`). Only keys the list knows are taken
  (`sortOf`): anything else is its default.

## Tables

`DataTable` (`web/src/components/data.tsx`):

- The header stays while the rows scroll (the table scrolls in its own box; the page does not scroll sideways).
- Numbers right-aligned in even digits; ids, numbers and addresses in the mono font.
- Long text cut to its column with the whole of it on hover (`Trunc`).
- Times as "3 min ago", the exact time on hover (`TimeText`).
- Clicking a row opens its detail; the row's other actions in its "⋯" menu (a link in a row stops the click).
- States: a skeleton of the table's shape on the first load; the old rows dimmed while the next page comes (not
  emptied); an empty list says why and what to do next; an error says what and offers "retry". Never a page that
  stays loading.

## Forms

- New and edit: a drawer from the right (`FormDrawer`): its body scrolls, its buttons stay at the bottom, the whole
  width on a phone. A result to copy (a token, install lines): `InfoDrawer`.
- A short confirmation (delete, regenerate, reject): the small dialog (`Confirm`). A destructive one is red and says
  what happens.
- A button that works shows a spinner and cannot be pressed again; the result is a toast (`useActionToast`).

## Text and look

- Every text in `web/src/lib/i18n.tsx`, English and Chinese.
- shadcn/ui components, the site's colours (`web/src/styles.css`); no colours written into a page.
