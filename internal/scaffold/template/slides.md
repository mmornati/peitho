---
title: Hello Peitho
author: Your Name
theme: {{THEME}}
lang: en
# brand:
#   primary: "#0B5FFF"
#   logo: ./assets/logo.svg
#   font: Inter
---

<!-- layout: cover -->
<!-- id: cover -->

# Hello Peitho

Slides as code, made for coding agents

<!-- notes:
Welcome everyone. These notes only show in the speaker notes panel (press N).
-->

---

<!-- id: why -->

## Why Peitho?

- Write slides in **Markdown**, one file per deck
- Build a **single self-contained HTML** file
- Every element gets a **stable id** for review comments
- Switch design systems with **one line**

---

<!-- layout: section -->

# Layouts

Every theme draws the same named layouts

---

<!-- layout: two-cols -->
<!-- id: compare -->

## Two columns

Write the left column first.

- Markdown in
- HTML out

::right::

Then the right one, after a `::right::` line.

```go
fmt.Println("peitho build slides.md")
```

---

<!-- layout: image-right -->
<!-- image: ./assets/diagram.svg -->

## Image on the right

The image is inlined in the HTML file, so the deck works offline.

---

<!-- layout: quote -->

> Persuasion is the art of making people see what you see.

Peitho, goddess of persuasion

---

<!-- layout: big-number -->

# 1 file

No server, no dependencies: open it, present it, send it.

---

<!-- layout: center -->
<!-- id: thanks -->

## Thank you

Press **O** for the overview, **N** for notes, **F** for fullscreen
