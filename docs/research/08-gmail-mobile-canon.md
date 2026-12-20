# 08 — The Gmail mobile canon: the Android and iOS apps, verified

> **Status:** research / evidence base for a native Moov mobile client. The mobile counterpart of [06 — The Gmail canon](06-gmail-canon.md) (behaviors, web) and [07 — The Gmail layout canon](07-gmail-layout-canon.md) (spatial IA, web). Where this document and 06 disagree about the web, 06 wins; where they disagree about the apps, this one wins. §20.3 records two corrections that this pass found in 06.
> **Date:** 2026-12-19 · **Retrieval date for every live citation: 2026-12-19.**
> **Method:** two parallel research passes — one on the interaction canon (information architecture, list, swipes, reading, triage, compose, search, accessibility), one on accounts and the system (sign-in, multiple accounts, notifications, offline, the settings schema, phone integration, privacy) — consolidated and re-verified by a reviewer. Every claim cites a Google-authored page fetched on the retrieval date: Gmail Help with the `co=GENIE.Platform%3DAndroid` / `%3DiOS` variants, Google Account / Workspace / Android Help, the Workspace Updates and Gmail blogs. Platform *mechanics* (notification channels, push delivery, default-mail-app requirements, credential storage) cite developer.android.com, firebase.google.com and developer.apple.com, and are marked as mechanics, not as Gmail canon. Quotes are verbatim, under 15 words, and were re-checked against the text extracted from the served HTML of each page; where a phrase could not be re-checked it is paraphrased and keeps its URL. Menu paths (Menu → Settings → …) are paraphrases of the cited page. What could not be sourced is in §19 and founds no decision.
> **Limitation of sources:** m3.material.io and the HTML pages of Apple's Human Interface Guidelines render client-side and returned no body; developer.android.com (which derives from Material 3) and the HIG's JSON data were used instead. Google publishes no row anatomy, dimensions or gesture timings for the apps — those are in §18.
> **Mandate (maintainers):** inherited from 06 — Gmail defines WHAT exists and WHY; on mobile, as on the web (07), it also defines the WHERE. Before pinning any quoted string in a test, re-verify it against the live page.

---

## 1. The Gmail filter, applied to the apps

The three-question filter of [06 §1](06-gmail-canon.md) applies unchanged: (1) does Gmail have it → adopt Gmail's mechanics, sourced; (2) if not, why not — (a) trust/impersonation, (b) privacy/tracking, (c) consent for data use, (d) surface-area discipline; (3) diverge only when the reason is a Google business artifact, never when it is a security or privacy stance, and only by a recorded maintainer arbitration (§20.1).

Tier legend — the same as 06, with the OUT tier made explicit:
**CORE** = a daily-driver mobile mail app must match it · **SEC** = expected, survivable without · **OUT (reason)** = filtered: *AI* (ML-gated, behind the consent toggle of 06 §4.1.4), *Google* (Google business artifact: Drive, Photos, Chat, Meet, Calendar smart features, Workspace-only admin), *surface* (06 §1 (d)), *false security* (06 §1 (a)). An item may carry a split tier (e.g. CORE for the concept, OUT for a Google-only variant).

Link labels: **A** = the Android variant of a Gmail Help article, **i** = the iOS variant, no letter = the platform-neutral article. Every label resolves to the full URL in §21.

## 2. The finding that reframes everything

**Non-Google accounts in the Gmail app are second-class, and Google is making that explicit.** Gmailify — the layer that gave third-party accounts spam protection, "Better email notifications on mobile", categories and faster search ([/16604719][w16604719]) — closed to new setups in January 2026 and is removed in January 2027 ([/17101213][w17101213], page dated Dec. 16, 2026). What remains for a third-party account in the app is, verbatim, "a standard IMAP connection" ([/16604719][w16604719]); Google adds that "Gmailify features, like spam protection and inbox organization, will no longer apply" ([/17101213][w17101213]). Third-party accounts are polled ("Sync frequency", [A/6562][a6562]); the sync guide warns "It can take up to 15 minutes for Gmail to sync" ([A/6383854][a6383854]); on iOS background fetching depends on Background App Refresh ([i/6383854][i6383854]).

**Consequence (arbitration A-M1, §20.1):** a Mailcow user who opens the Gmail app today already gets exactly the degraded experience. Gmail-class parity for Moov on mobile is **the Google account in the Gmail app** — real push, rich settings, server-side features — never "Other (IMAP)".

## 3. Information architecture

| # | Item | Tier | Source |
|---|---|---|---|
| 3.1 | **Search box at the top** as the primary element: "At the top, in the search box, tap Search in mail." Same on both platforms. | CORE | [A/6593][a6593], [i/6593][i6593] |
| 3.2 | **Account avatar inside the search bar, top right**: "At the top right, in the search bar, tap Profile" — the single entry point to switch and add accounts. | CORE | [A/6078445][a6078445], [i/6078445][i6078445] |
| 3.3 | **Navigation drawer, top left** ("At the top left, tap Menu"): folders/labels, Snoozed, Scheduled, All mail, Spam, Trash, Manage subscriptions, All inboxes; labels can be created from it. | CORE | [A/118708][a118708], [A/7622010][a7622010], [A/9214606][a9214606], [A/15433283][a15433283] |
| 3.4 | **All inboxes** (unified multi-account inbox) in the drawer: "you can find all your emails in one place". | CORE when more than one account | [A/6078445][a6078445], [i/6078445][i6078445] |
| 3.5 | **Compose as a floating button, bottom right**: "tap Compose in the bottom-right corner" (Android) / "tap Compose at the bottom right" (iOS). | CORE | [A/6584][a6584], [i/6584][i6584] |
| 3.6 | **Bottom navigation bar** exists only for Google apps: "Show Chat in Gmail in the bottom navigation bar", the same for Meet, and "Toggle whether to show the AI Inbox in the bottom navigation bar." | OUT (Google: Chat/Meet; AI: AI Inbox) | [A/6562][a6562] |
| 3.7 | "Hide bottom navigation on scroll" setting, identical on both platforms. | OUT (moot without a bottom bar — A-M4) | [A/6562][a6562], [i/6562][i6562] |
| 3.8 | **AI Inbox** in the app menu, described as helping users "catch up on what matters most" (Workspace rollout, October 2026). | OUT (AI) | [Workspace Updates 2026-10][wsu-ai-inbox] |
| 3.9 | **Inbox categories** (Primary/Social/Promotions/Updates/Forums); "To turn off categories, change your inbox type." | OUT (AI) — deferred to the AI phase on the web too | [A/3094499][a3094499] |
| 3.10 | **Inbox types**: "Default Inbox", "Important first", "Unread first", "Starred first", "Priority Inbox". | SEC (Unread/Starred first — deterministic) · OUT (AI) (Important first, Priority) | [A/6562][a6562] |
| 3.11 | **Large screens: two panes with a draggable divider** (Android, April 2025): "Introducing draggable dividers on large screen Android devices", with a choice of one or two panes. | CORE on tablets/foldables | [Workspace Updates 2025-04][wsu-dividers] |
| 3.12 | **List-detail platform pattern** (mechanics, Android): side by side when expanded; compact/medium "show either the list or the detail"; on narrowing "the detail pane remains visible and the list pane is hidden"; "pressing the back button redisplays the list". | CORE (convention) | [developer.android.com: canonical layouts][dev-canonical] |
| 3.13 | **iPadOS** (mechanics): the HIG cites Mail as a table inside a split view — "such as Mail in iPadOS and macOS". | CORE on iPad | [HIG: lists and tables][hig-lists] |
| 3.14 | **Two settings levels** (Android, current experience): General settings apply "to all the Google Accounts you've added"; account settings "only apply to the account you selected". The November 2026 redesign opens settings "directly for your currently active email account": "Settings are different per account." | CORE (the model) | [A/6562][a6562] |

## 4. Conversation list and selection

| # | Item | Tier | Source |
|---|---|---|---|
| 4.1 | **Sender image = selection control.** iOS: "you'll select messages by tapping the sender's profile image"; off → checkboxes. Android "Sender image": off → "touch and hold a message to select it." | CORE | [i/6562][i6562], [A/6562][a6562] |
| 4.2 | **Multi-select by long press**: "Touch and hold a message or multiple messages." Actions then appear at the top ("At the top, tap Delete"). | CORE | [A/6576][a6576], [i/6576][i6576], [A/7401][a7401] |
| 4.3 | **Selection cap**: "By default, Gmail selects up to 50 messages to delete." | SEC | [A/7401][a7401] |
| 4.4 | **Star in the row**: "To the right of the message or subject, tap Star". Superstars are not mentioned on mobile. | CORE (basic star) | [A/5904][a5904] |
| 4.5 | **Sender identity = initials**, logos only via BIMI (inherited). | CORE | [06 §1](06-gmail-canon.md) |
| 4.6 | **Density**: "Default", "Comfortable", "Compact". | SEC (already in the web client) | [A/6562][a6562], [A/5900][a5900], [i/5900][i5900] |
| 4.7 | **Conversation view** on/off, same grouping as the web ("Sent within one week of a previous message"; split at "more than 100 emails"); Android has a separate toggle for IMAP and POP3 accounts; "this setting may take some time to apply." | CORE | [A/5900][a5900] |
| 4.8 | **Manual refresh**: "In your inbox, from the top, swipe down." | CORE | [i/6383854][i6383854], [A/6383854][a6383854] |
| 4.9 | Refresh with an external keyboard: Ctrl + u. | SEC | [A/6594][a6594] |

## 5. Swipe actions

| # | Item | Tier | Source |
|---|---|---|---|
| 5.1 | **Two configurable swipes, left and right**: "Change what happens when you swipe left or right". | CORE | [A/6562][a6562], [i/6562][i6562] |
| 5.2 | **Android set**: Archive, Delete, Mark as read/unread, Move to, Snooze, **Mute**. | CORE | [A/6562][a6562] |
| 5.3 | **iOS set**: Archive, Trash, Mark as read/unread, Snooze, Move to…, **None** — no Mute. | CORE | [i/6562][i6562] |
| 5.4 | **Default = archive**: "a left or right swipe archives a message by default", unless the user changed "When removing messages, I prefer to..." — the archive-vs-delete preference also governs the default swipe. | CORE | [i/6562][i6562] |
| 5.5 | Path: Menu → Settings → Inbox customizations → Mail swipe actions → Right swipe / Left swipe (paraphrase; Android's older experience keeps it under General settings). | — | [A/6562][a6562], [i/6562][i6562] |
| 5.6 | **Screen readers**: "Your custom actions still apply when you use VoiceOver."; the rotor must be set to "Actions". Every swipe verb must exist as an accessible action. | CORE | [i/6562][i6562] |
| 5.7 | Accessibility guidance lists swipe actions among the things to adjust — swipes must be switchable off. | CORE | [A/1350419][a1350419] |
| 5.8 | **Optional confirmations**: "Choose to get a confirmation before you delete, archive, or send messages." (default unsourced) | SEC | [A/6562][a6562] |
| 5.9 | **Undo snackbar** (mechanics): after a delete "a snackbar appears to confirm the action and offer an Undo option"; "Snackbars disappear after a few seconds." Gmail's own duration is unsourced. | CORE (pattern) | [developer.android.com: snackbar][dev-snackbar] |

## 6. Reading a conversation

| # | Item | Tier | Source |
|---|---|---|---|
| 6.1 | **Reply / Reply all / Forward at the foot of the message**: "At the bottom of the message, tap:". | CORE | [A/6585][a6585] |
| 6.2 | **Default reply action**: "Choose whether tapping reply default-selects Reply or Reply all." | SEC | [A/6562][a6562] |
| 6.3 | **Auto-advance**: "Choose which screen displays after you delete or archive an email." — older, newer, or the list. | SEC | [A/6562][a6562] |
| 6.4 | **Auto-fit messages**: "Automatically shrink emails to fit your screen size." | CORE (desktop HTML on a small screen) | [A/6562][a6562] |
| 6.5 | **Images**: "Set to show images immediately or ask you first."; "Ask before displaying external images (also disables dynamic email)"; in the message, "Show pictures" (Android) / "Display images" (iOS). | CORE | [A/6562][a6562], [A/145919][a145919], [i/145919][i145919] |
| 6.6 | **Suspicious mail withholds images**: "you won't see images automatically"; proxy rationale: "Senders can't use image loading to get information about your computer or location." | CORE | [A/145919][a145919], [i/145919][i145919] |
| 6.7 | **Links inside the app**: "Force links to open inside Gmail rather than open in another browser window." | SEC | [A/6562][a6562] |
| 6.8 | **Attachments**: tap to open, download, save photos to the device; "Save to Drive". | CORE (open/download/share) · OUT (Google: Drive) | [A/30719][a30719], [i/30719][i30719] |
| 6.9 | **Suspicious attachment warning**: "Gmail notifies you about suspicious attachments in the email." | CORE | [A/30719][a30719] |
| 6.10 | **Unsubscribe**: "Next to the sender's name, tap Unsubscribe."; "Go to website" fallback; "it may take a few days". | CORE | [A/15433283][a15433283] |
| 6.11 | **Manage subscriptions** in the mobile drawer. | SEC | [A/15433283][a15433283] |
| 6.12 | **Print**: "You can print individual messages or all messages inside a conversation."; More → Print all. | SEC | [A/8255][a8255], [i/8255][i8255] |
| 6.13 | **Unauthenticated sender**: a question mark next to the sender's name means "the message isn't authenticated." Android: "View security details" ("Mailed by" / "Signed by"); iOS: "You can't check authentication on your iPhone or iPad." | CORE | [A/180707][a180707], [i/180707][i180707] |
| 6.14 | **Phishing warnings**: Gmail "might show a warning or move the email to Spam". | CORE | [/8253][w8253] |
| 6.15 | **Show original / full headers**: only computer steps are documented ("From a browser, open Gmail"). | SEC (deferrable) | [A/29436][a29436] |

## 7. Triage verbs on mobile

| Verb | Mobile evidence | Tier | Source |
|---|---|---|---|
| Archive | Long press → Archive at the top; "If someone replies to a message you archive, it returns to your inbox." | CORE | [A/6576][a6576], [i/6576][i6576] |
| Delete | "At the top, tap Delete"; 30 days in Trash; "At the top, tap Empty trash now." | CORE | [A/7401][a7401] |
| Archive vs delete preference | iOS: "When removing messages, I prefer to..." | CORE | [i/6562][i6562] |
| Snooze | More (top right) → Snooze; "Choose a later day and time to get the email."; returns "to the top of your inbox"; also a swipe; a reminder arrives "when a snoozed email reaches the specified time." | CORE | [A/7622010][a7622010], [i/7622010][i7622010] |
| Mute | Long press → More → Mute; the same three escape hatches as the web ("The message is only sent to you." …). | CORE (swipe on Android; menu-only on iOS) | [A/16594169][a16594169] |
| Spam / not spam | More → "Report spam" / "Report not spam"; "Emails you report as spam are added to Spam." | CORE | [A/1366858][a1366858], [i/1366858][i1366858] |
| Report phishing | Not in the app menu on either platform; a web form is linked instead. | SEC | [A/1366858][a1366858], [/8253][w8253] |
| Block sender | More → Block "{sender}"; "After you block the sender, all future emails from them go to Spam." | CORE | [A/8151][a8151] |
| Star | In the row (§4.4). | CORE (basic) | [A/5904][a5904] |
| Read / unread | Swipe on both; external keyboard Shift+i / Shift+u. | CORE | [A/6562][a6562], [i/6562][i6562], [A/6594][a6594] |
| Move / label | "Choose the label you want to move the email to."; labels can be created in the app ("Enter a label name."). | CORE | [A/118708][a118708] |
| Important | "You can't change this setting from the Gmail app." | OUT (AI) | [A/186543][a186543] |
| Print | More → Print all (§6.12). | SEC | [A/8255][a8255] |
| Undo action | Snackbar + Undo (platform pattern, §5.9); Gmail's undoable set unsourced. | CORE | [developer.android.com: snackbar][dev-snackbar] |
| External keyboard (Android) | "If you plug an external keyboard into your Android device" — c, r, a, f, e, #, s, m, !, j/k, Ctrl+Enter, Ctrl+u. | SEC (CORE on tablets) | [A/6594][a6594] |

## 8. Compose

| # | Item | Tier | Source |
|---|---|---|---|
| 8.1 | **Entry**: Compose button, bottom right (§3.5). | CORE | [A/6584][a6584], [i/6584][i6584] |
| 8.2 | **Attach** (top right): Photos, Camera, Files, Drive (Android); Photos, Camera, Files, Google Photos, Google Drive (iOS). | CORE (Photos/Camera/Files) · OUT (Google: Drive, Google Photos) | [A/6584][a6584], [i/6584][i6584] |
| 8.3 | **25 MB limit**: "For personal Gmail accounts, the limit is 25 MB."; over the limit, Gmail "adds it as a Google Drive link in the email." | CORE (a clear limit) · OUT (Google: the Drive fallback) | [A/6584][a6584], [i/6584][i6584] |
| 8.4 | **Up to 5 photos at a time**; on iOS a single photo goes inline unless "Send as attachment" (and back with "Send inline"). | SEC | [A/6584][a6584], [i/6584][i6584] |
| 8.5 | **Send while the attachment is still uploading**: "You can send an email even if the attachment is still uploading." | CORE | [A/6584][a6584], [i/6584][i6584] |
| 8.6 | **Mobile signature**: "Set up an app-specific signature to emails sent from your device."; "Your mobile signature is different from your signature from Gmail on the web."; without one, the web signature is used. iOS: "Mobile Signature" toggle, per account. | CORE | [A/6562][a6562], [A/8395][a8395], [i/8395][i8395] |
| 8.7 | **Schedule send**: More → Schedule send; "You can have up to 100 scheduled emails."; "When you cancel a scheduled email, it becomes a draft." | CORE | [A/9214606][a9214606], [i/9214606][i9214606] |
| 8.8 | **Undo send**: after sending, a "Sent" message with the option to Undo; "Tap Undo." | CORE | [A/2819488][a2819488], [i/2819488][i2819488] |
| 8.9 | **Rich text**: "Make messages easier to read with bold, colors, and other formats." | SEC | [/7240188][w7240188] |
| 8.10 | **Vacation responder** in the app, same semantics as the web: starts at 12:00 AM, re-sends only after four days, "Send only to my Contacts", no replies to spam or lists — a server-side function. | CORE | [A/25922][a25922], [i/25922][i25922] |
| 8.11 | **Confidential mode**: expiry, SMS passcode, disable forward/copy/print/download — while Google admits recipients "can still take screenshots or photos of your emails". | OUT (Google + false security) | [A/7674059][a7674059] |
| 8.12 | **Smart Compose** ("powered by machine learning"), **Smart Reply**, **Proofread**. | OUT (AI) | [A/9116836][a9116836], [A/6562][a6562], [i/6562][i6562] |

## 9. Search

| # | Item | Tier | Source |
|---|---|---|---|
| 9.1 | **Box at the top** (§3.1). | CORE | [A/6593][a6593], [i/6593][i6593] |
| 9.2 | **Suggestions while typing**: "Gmail suggests search terms as you enter words." | CORE | [A/6593][a6593], [i/6593][i6593] |
| 9.3 | **Chips under the box** ("under the search box, tap a chip:"): Label, From, To, Attachment, Date, Is unread; iOS adds Exclude calendar updates and Is encrypted; Android's Attachment chip has file-type sub-options. | CORE | [A/6593][a6593], [i/6593][i6593] |
| 9.4 | **Operators** typed into the box ("you can use search operators, like words or symbols"), e.g. `after:` `before:` `has:attachment`. | CORE | [A/6593][a6593], [i/6593][i6593] |
| 9.5 | **Sort**: "select Most relevant or Most recent." | SEC | [A/6593][a6593] |
| 9.6 | **Offline search**: "you can only search for emails synced with your device." | CORE | [A/6593][a6593], [i/6593][i6593] |
| 9.7 | `in:anywhere` includes Spam and Trash. | SEC | [A/6593][a6593] |
| 9.8 | **Clear search history** ("Erase past search terms to reset suggestions."). | SEC | [A/6562][a6562], [i/6562][i6562] |

## 10. Adding an account

| # | Item | Tier | Source |
|---|---|---|---|
| 10.1 | **Single entry point: the avatar** → "Add another account", on both platforms. | CORE | [A/6078445][a6078445], [i/6078445][i6078445] |
| 10.2 | **Google account**: Add another account → Google → "follow the steps on the screen"; with 2-Step Verification, "Google asks you to complete a specific second step". The flow is Google's identity flow, not the mail client's. | CORE (the pattern) · OUT (Google identity) | [A/6078445][a6078445], [i/6078445][i6078445] |
| 10.3 | **Non-Google, automatic**: pick a provider from a list ("like Outlook, iCloud Mail, or Yahoo"). Auto-setup exists only for listed providers; no generic discovery is documented. | CORE (concept: the user never sees servers) | [A/6078445][a6078445] |
| 10.4 | **Non-Google, manual** — Android: Other → address → Next → "Personal (IMAP)" → password → Next → "Enter the IMAP settings"; iOS: "Other (IMAP)" → address → server settings. Google tells the user to search the provider's site for IMAP settings, e.g. "IMAP port: 993", "Security type: SSL/TLS". | Reference — the bar to **beat** | [A/6078445][a6078445], [i/6078445][i6078445] |
| 10.5 | **Third-party 2FA**: "Use an alternative sign-in method, like app passwords, to complete setup."; on failure, "check with your email provider." | CORE (the problem) — see A-M2 | [A/6078445][a6078445] |
| 10.6 | **App passwords are a last resort for Google itself**: "App passwords aren't recommended and are unnecessary in most cases". | CORE (principle) | [/185833][acct185833] |
| 10.7 | **Security errors in manual setup**: "Email security not guaranteed" — Google offers to continue with "Security type" → None, an unencrypted connection. Certificate errors by name: "Certificate not trusted", "Certificate expired or not yet valid", "Certificate has been changed", "Certificate subject and hostname mismatch", "Certificate not found"; remedy: More info → Share, to report it to the provider. | CORE (named certificate errors) · **not adopted**: the downgrade to None (A-M2) | [A/6078445][a6078445] |
| 10.8 | **Other named errors** (Android): "There was a problem securing the connection", "Too many refreshes", "The requested folder was not found", "Internal error". | SEC | [A/6185230][a6185230] |
| 10.9 | **Exchange ActiveSync** is documented only via Android Enterprise system settings: "Gmail supports Microsoft® Office 365 and Exchange ActiveSync accounts". | OUT (surface — Mailcow speaks IMAP, and JMAP through Moov) | [Android Enterprise /9412194][work9412194] |
| 10.10 | **POP** remains in the app on Android only: "using IMAP, or POP on Android". | OUT (surface) | [/17101213][w17101213] |

## 11. Multiple accounts

| # | Item | Tier | Source |
|---|---|---|---|
| 11.1 | **Account switcher = the avatar**: "At the top right, tap Profile" → "Select the account."; delegation confirms the same "account switcher menu". | CORE | [A/6562][a6562], [A/138350][a138350] |
| 11.2 | **All inboxes** in the drawer (§3.4); ordering, bulk actions and reply identity are unsourced. | CORE (existence) | [A/6078445][a6078445], [i/6078445][i6078445] |
| 11.3 | **Remove an account**: avatar → "Manage accounts on this device" → Remove (Android) / "Remove from this device" (iOS). Removal is local; the account is untouched. | CORE | [A/6078445][a6078445], [i/6078445][i6078445] |
| 11.4 | **Per-account notifications**: with several accounts in the app, "update this setting for each account." | CORE | [A/1075549][a1075549], [i/1075549][i1075549] |
| 11.5 | **Per-account mobile signature** (iOS): "you need to change this setting for each account." | CORE | [i/8395][i8395] |
| 11.6 | Delegated accounts appear in the switcher marked "Delegated". | OUT (surface — no delegation in scope) | [A/138350][a138350] |

## 12. Notifications

| # | Item | Tier | Source |
|---|---|---|---|
| 12.1 | **Default scope**: "By default, notifications are turned on for any messages in your Primary inbox." (iOS: the Primary label). With categories, only the Primary category notifies. | CORE (concept: notify what matters, not everything) · OUT (AI: categories) | [A/1075549][a1075549], [i/1075549][i1075549], [i/3094499][i3094499] |
| 12.2 | **Levels, per account**: "Select All or High priority only." / "Select None." The Workspace user guide names the iOS option "All new emails". | CORE (All / None) | [A/1075549][a1075549], [Workspace /9308767][ws9308767] |
| 12.3 | **"High priority only"**: messages "that Gmail thinks requires your immediate attention"; "You can't control which emails are marked as high priority."; it "overrides your notification settings for other labels". | OUT (AI) | [A/1075549][a1075549] |
| 12.4 | **Per-label notifications** (Android): Manage labels → label → Sync messages ("Last 30 days" or "All") → Label notifications; "You must sync messages for a label before you can enable notifications for it." | CORE (per folder) | [A/1075549][a1075549] |
| 12.5 | **Sound per account**; "Silent" turns off "all notification sounds for your account"; Android also "Inbox sound & vibrate". | CORE | [A/1075549][a1075549], [A/6562][a6562] |
| 12.6 | **System permission first**: Android → "All Gmail notifications" (the system's channel screen); iOS: turn on device notifications first. | CORE | [A/1075549][a1075549], [i/1075549][i1075549] |
| 12.7 | **Badge counts** are part of the account's notification settings (Android redesign). What the iOS badge counts is unsourced. | CORE | [A/6562][a6562] |
| 12.8 | **Actions on the notification**: Android "Make Delete or Archive the default action" at the foot of an expanded notification (a device-level setting); iOS: "swipe it to the left to Reply or Archive." | CORE | [A/6562][a6562], [Workspace /9308767][ws9308767] |
| 12.9 | **Timeliness**: "up to 15 minutes" to sync, longer after inactivity; iOS needs Background App Refresh "To download emails when you're not using the Gmail app". | CORE (Moov must be real push) | [A/6383854][a6383854], [i/6383854][i6383854] |
| 12.10 | **Android channels** (mechanics): since Android 8.0 every notification is assigned to a channel, which the user then fully controls; multi-account apps should create a channel group per account. | CORE | [developer.android.com: channels][dev-channels] |
| 12.11 | **Lock screen** (mechanics): visibility is user-controlled per channel; a write action from the lock screen can require unlocking (`setAuthenticationRequired()`, Android 12+); Android Help offers hiding sensitive notification content per app. | CORE | [developer.android.com: notifications][dev-notifications], [Android Help /9079661][and9079661] |
| 12.12 | **Grouping** (mechanics): summary groups since Android 7.0; the system auto-groups an app's notifications past a threshold; direct reply since 7.0. | CORE | [developer.android.com: notifications][dev-notifications] |
| 12.13 | **Android push** (mechanics): FCM high priority is delivered immediately when possible, but must result in a user-visible notification or it is deprioritized. | CORE | [Firebase: message priority][fcm-priority] |
| 12.14 | **iOS push** (mechanics): silent pushes are low priority and should be limited to a few per hour; a Notification Service Extension can decrypt an encrypted payload within roughly 30 seconds, and requires `mutable-content` plus a visible alert; actionable categories and text-input reply actions; the Time Sensitive interruption level. | CORE | [Apple: background updates][apple-bg], [Apple: modifying content][apple-nse], [Apple: actionable types][apple-actions], [Apple: time sensitive][apple-ts] |
| 12.15 | Chat/Meet notifications, Meet ringing. | OUT (Google) | [A/6562][a6562] |

## 13. Sync and offline

| # | Item | Tier | Source |
|---|---|---|---|
| 13.1 | **Sync Gmail** (per account): on — "you'll get notifications and new emails automatically"; off — pull down to refresh. | CORE | [A/6562][a6562] |
| 13.2 | **Days of mail to sync** (per account): "Any messages that aren't synced won't be available offline." iOS: Data usage → Sync settings. Values and default unsourced. | CORE | [A/6562][a6562], [i/6383854][i6383854] |
| 13.3 | **Per-label sync**: "Last 30 days" or "All" (also the precondition for per-label notifications). | CORE | [A/1075549][a1075549] |
| 13.4 | **Attachments**: "automatically downloaded if you're on Wi-Fi"; otherwise "you can still download attachments manually." | CORE | [A/6562][a6562] |
| 13.5 | **Limit data usage**: "Restrict Gmail's background mobile data consumption." | SEC | [A/6562][a6562] |
| 13.6 | **Sync frequency** for IMAP/POP accounts ("Choose how the app checks for new mail.") — confirms they are polled. | Reference (Moov should never need it) | [A/6562][a6562] |
| 13.7 | **Outbox offline**: documented for Gmail on the web only ("Outbox" folder); no mobile variant of the page. | CORE (by the web canon) | [/1306849][w1306849] |
| 13.8 | **Delete on server** for IMAP accounts is a server setting in the app. | SEC | [A/6562][a6562] |
| 13.9 | **What is local**: "If your device is low on storage space, the Gmail app doesn't sync."; clearing app data removes drafts, signature, ringtone and other settings — so those live on the device. | CORE (evidence of what is local) | [A/6383854][a6383854] |

## 14. The mobile settings schema

**Android, current experience** ([A/6562][a6562]):
- *General (device, all accounts):* Default notification action (Delete/Archive) · Conversation view · Swipe actions · Sender image · Default reply action · Auto-fit messages · Auto-advance (older / newer / list) · Open weblinks in Gmail · Action confirmations (delete / archive / send).
- *Per account:* Inbox type · Inbox categories · Notifications · Inbox sound & vibrate · Signature · Vacation responder · Smart Reply · Sync Gmail · Days of mail to sync · Manage labels · Download attachments · Images · Hide bottom navigation on scroll.
- *IMAP/POP accounts only:* Account name · Your name · Sync frequency · Server settings (server, ports, security, password, delete on server).

**Android, November 2026 redesign** (same page; gradual rollout): six categories for the active account — Account (add/unlink) · Apps in Gmail (Chat, Meet) · Notifications (email notifications incl. badge counts) · Inbox (AI Inbox; Inbox type; Inbox customizations: auto-advance, categories, density, conversation view, mail swipe actions, inbox tips, nudges; Email preferences: action confirmations, auto-fit, default reply action, images, dynamic email, open web links) · Compose and reply (vacation responder, mobile signature, Smart Reply, Smart Compose, Proofread) · General (theme Light/Dark/System default; hide bottom navigation; data usage; data privacy incl. smart features, package tracking, clear search history, "Clear picture approvals"; server settings for "Third-party POP or IMAP accounts only").

**iOS** ([i/6562][i6562]): Show Sender Images · Swipe actions · Notifications · Labels · Mobile signature · Vacation responder · Smart Reply · Clear search history · Privacy settings (Contacts/Photos). Explicit note: "Some Gmail settings can only be changed on a computer."

| # | Item | Tier | Source |
|---|---|---|---|
| 14.1 | **Theme** Light / Dark / System default; "You can't choose a custom background in the Gmail app." | CORE | [A/6562][a6562] |
| 14.2 | **Administrative settings are web-only**: for forwarding, filters and "Send mail as" — "You can't check these settings from the Gmail app." | Reference (basis of A-M6) | [A/7036019][a7036019], [i/7036019][i7036019] |
| 14.3 | **Device vs account, as documented**: device — Android General settings, mobile signature, local drafts/ringtone (§13.9); account — vacation responder (the same server function as the web). Everything else: unsourced (§19). | — | [A/6562][a6562], [A/6383854][a6383854], [A/25922][a25922] |
| 14.4 | Smart Reply / Smart Compose / Proofread / AI Inbox / Nudges / Package tracking / Inbox tips. | OUT (AI) | [A/6562][a6562], [A/15604322][a15604322] |

## 15. Phone integration

| # | Item | Tier | Source |
|---|---|---|---|
| 15.1 | **Default mail app on iOS**: "you can set Gmail as the default app when you compose new emails"; the Google Account page names iOS 18.0 or later. | CORE | [/10079967][w10079967], [/16262222][acct16262222] |
| 15.2 | **Apple's default-mail-client requirements** (mechanics): a managed entitlement; the app must declare the `mailto:` scheme and be able to send to and receive from any address. | CORE | [Apple: mail-client entitlement][apple-mailclient] |
| 15.3 | **`mailto:` and the share sheet on Android** (mechanics): `ACTION_SENDTO` with `mailto:` (only email apps handle it); `ACTION_SEND` / `ACTION_SEND_MULTIPLE` with `EXTRA_STREAM`; `EXTRA_EMAIL/CC/BCC/SUBJECT/TEXT`. | CORE | [developer.android.com: common intents][dev-intents] |
| 15.4 | **Device contacts** (iOS): once permitted, Gmail can "Autocomplete contacts from your device when you write messages"; photos "only when you attach photos". | CORE | [i/6562][i6562] |
| 15.5 | **Widgets**: Android "Gmail" (recent inbox mail) and "Gmail label" (Android 9+); iOS home screen (iOS 14+), lock screen (iOS 16+), account chosen via Edit Widget. | SEC | [A/10187263][a10187263], [i/10187263][i10187263] |
| 15.6 | **Calendar invitations**: Yes/No/Maybe inside the invitation; one-tap RSVP from the list needs Workspace smart features and is suppressed for unverified senders, conflicts, recurrence, or Compact density. | SEC (RSVP in the message — standard iMIP) · OUT (AI + Google: RSVP from the list) | [A/17045408][a17045408], [i/17045408][i17045408] |
| 15.7 | **Biometric lock**: Gmail has none of its own; on iOS it defers to the system ("lock it with your Face ID", iOS 18+). Android: none documented. | SEC (defer to the OS) | [i/7036019][i7036019] |
| 15.8 | **Open web links in the app**: "links will open in your Gmail app". | SEC | [A/6562][a6562] |
| 15.9 | **Credential storage** (mechanics): the iOS Keychain is an encrypted database; Android Keystore keys stay non-exportable and can require user authentication. | CORE | [Apple: Keychain services][apple-keychain], [developer.android.com: Keystore][dev-keystore] |

## 16. Privacy and security on mobile

| # | Item | Tier | Source |
|---|---|---|---|
| 16.1 | **Images shown by default, behind the proxy**: by default, "when you get an email with an image, you'll see the image automatically."; senders cannot read location or "set or read cookies". | CORE (Moov's proxy already exists) | [A/145919][a145919], [i/145919][i145919] |
| 16.2 | **Ask before displaying** per account; suspicious senders never auto-load (§6.5–6.6). | CORE | [A/145919][a145919] |
| 16.3 | **Revoke image approvals**: "Clear picture approvals: Revoke approval for senders you previously allowed." | SEC | [A/6562][a6562] |
| 16.4 | **Authentication indicator** and details (§6.13); iOS lacks the details view. | CORE | [A/180707][a180707], [i/180707][i180707] |
| 16.5 | **External recipient warnings**: "External recipient warnings aren't available for personal Gmail accounts" — a Workspace admin setting. | OUT (Google: Workspace) — a SEC candidate for corporate domains | [Workspace /7380041][ws7380041] |
| 16.6 | **Confidential mode** (§8.11). | OUT (Google + false security) | [A/7674059][a7674059] |
| 16.7 | **What the device keeps**: synced mail per "Days of mail to sync", local drafts/signature/settings, Wi-Fi-downloaded attachments. Encryption at rest and cleanup on account removal: unsourced. | CORE | [A/6562][a6562], [A/6383854][a6383854] |
| 16.8 | **Keeping the app updated**: "When you update your app, you get the latest security updates." | SEC | [A/7036019][a7036019] |

## 17. Accessibility and input

| # | Item | Tier | Source |
|---|---|---|---|
| 17.1 | **Screen readers** (TalkBack / VoiceOver) "Describe Gmail elements and content as you perform actions." and "Inform you about alerts and notifications." | CORE | [A/1350419][a1350419], [i/1350419][i1350419] |
| 17.2 | **Text scaling**: Google defers to the OS's text scaling. | CORE | [A/1350419][a1350419] |
| 17.3 | **Dynamic Type** (mechanics): "Make sure your app's layout adapts to all font sizes." | CORE | [HIG: typography][hig-typography] |
| 17.4 | **Theme** follows the system (§14.1). | CORE | [A/6562][a6562] |
| 17.5 | **Swipes switchable off and exposed as accessible actions** (§5.6–5.7). | CORE | [i/6562][i6562], [A/1350419][a1350419] |
| 17.6 | **External keyboard** (§7). | SEC (CORE on tablets) | [A/6594][a6594] |

## 18. Platform differences (Android vs iOS)

| Topic | Android | iOS |
|---|---|---|
| Swipe action set | Archive / Delete / Read-unread / Move to / Snooze / **Mute** | Archive / Trash / Read-unread / Snooze / Move to… / **None** |
| Selection | "Sender image" setting; off → touch and hold | "Show Sender Images"; off → checkboxes |
| Manual IMAP setup | Other → address → "Personal (IMAP)" → password → server settings | "Other (IMAP)" → address → server settings |
| POP in the app | Yes | No |
| Settings structure | General (device) + account; November 2026 redesign: per active account, 6 categories | One flat list; "Some Gmail settings can only be changed on a computer." |
| Per-label notifications | Yes ("Manage labels", needs label sync) | Undocumented |
| Notification action | "Default notification action" (Delete / Archive) | Swipe the notification: Reply or Archive |
| Background sync | "Sync Gmail" + system account sync; "up to 15 minutes" | Depends on Background App Refresh |
| Authentication details | "View security details" | "You can't check authentication on your iPhone or iPad." |
| Attach sources | Photos / Camera / Files / Drive | Photos / Camera / Files / Google Photos / Google Drive; single photo inline by default |
| Mobile signature | A setting in the signature/compose settings | "Mobile Signature" toggle, per account |
| External keyboard shortcuts | Documented | Undocumented |
| Large screens | Draggable divider, one or two panes; list-detail canonical layout | Split view, as Mail in iPadOS |
| Widgets | Inbox + Label (Android 9+) | Home screen (iOS 14+), lock screen (iOS 16+), account switch in widget |
| Default mail app | `mailto` / `SEND` intents (system chooser) | Managed entitlement + Default Apps (iOS 18+ per Google) |
| Biometric lock | Undocumented | System "Lock or hide an app" (iOS 18+) |
| Search chips | Attachment with file-type sub-options | Adds "Exclude calendar updates", "Is encrypted" |

Sources: the rows restate items above, each with its citation.

## 19. UNSOURCED register (nothing below founds a decision)

Nothing here could be verified on a Google-authored page on the retrieval date. It may be true; it is not used as a basis.

**Interaction:** exact row anatomy on mobile (order of sender/subject/snippet/date, attachment chips in the list, unread bold, thread count) · pull-to-refresh as a *list* gesture beyond the sync-troubleshooting step (§4.8) · pagination / load-more / infinite scroll and empty states · Gmail's undo snackbar duration and the set of undoable actions; undo-send duration and configurability on mobile (the web page lists 5/10/20/30 s, the mobile one does not) · "Select all" on Android (press only) · swiping between conversations in the reader (only the title of a 2013 iPhone blog post, [Gmail blog 2013][gblog-2013]) · message collapse/expand and "Show trimmed content" on mobile (sourced on desktop only, [/11468381][a11468381]) · the "From"/alias picker in the app (/22370 gives computer steps only) · recipient chips and autocomplete, Cc/Bcc, draft autosave, inline vs full-screen reply · swipe scope, device vs account (older experience: General = device; redesign: under Inbox, per account — ambiguous) · "None" as an Android swipe action · Show original / full headers in the app · saving attachments to Files on iOS in detail · Material 3 guidance for the extended FAB, navigation drawer and snackbar (m3.material.io returned no body) · swipe actions in Apple's HIG · bottom bar disappearing when Chat/Meet are hidden (press only) · AI Inbox in the consumer bottom bar (contradictory press) · densities in dp and avatar sizes · Gmail-specific TalkBack behavior (only the generic accessibility page exists).
**Accounts and system:** swiping on the avatar to switch accounts (community forums only) · All inboxes behavior (order, reply identity, bulk actions) · meaning of "You can add up to 5 email addresses to your Gmail account" (linked addresses or app accounts) · Exchange inside the app's add-account flow (community only; Android Enterprise places it in system settings) · values, default and range of "Days of mail to sync" (only third-party sources) · values of "Sync frequency" · iOS sync options beyond the days setting · exact notification content (sender/subject/snippet) and whether Gmail groups by conversation · Reply from the notification on Android (press and generic Android Help only) · what the iOS badge counts · per-label sound or vibration · Outbox in the mobile app · saving attachments to other apps · Android contact-autocomplete source · app shortcuts (long press on the icon) · Siri / Assistant · external recipient warnings in the mobile app · encryption at rest and local cleanup when an account is removed · RSVP for non-Google (iMIP) invitations in the app · which settings besides the vacation responder sync with the account · default of "Default notification action" and its iOS equivalent · whether the "Personal (IMAP)" screen also offers Exchange and POP3.

## 20. Design consequences for a Mailcow app

### 20.1 Maintainer arbitrations (2026-12-19)

- **A-M1:** The bar is the Google account in the Gmail app, not "Other (IMAP)" (Gmailify retirement, polled IMAP up to 15 min).
- **A-M2:** Sign-in = the user types their address in the app; the app discovers that domain's Moov host and opens that host's own branded sign-in page in the system browser sheet (ASWebAuthenticationSession / Custom Tabs, OAuth 2.0 + PKCE for native apps); the password is typed there and never handled by the app. A QR/link pairing from the signed-in web app is the shortcut. No host/port/security fields ever; no app passwords; TLS only, never a "Security type: None" downgrade.
- **A-M3:** Swipe action set = Android's (includes Mute) on both platforms; default Archive both sides; every swipe verb also exposed as an accessible action and in the overflow menu.
- **A-M4:** No bottom navigation bar (Gmail's exists only for Chat/Meet/AI, all OUT).
- **A-M5:** Notifications levels All / None + per-folder; "High priority only" OUT until the AI phase; deterministic default = Inbox only.
- **A-M6:** Administrative settings (filters, forwarding, send-as) may stay on the web in the first mobile release, as Gmail does.

### 20.2 Consequences

1. **The competitor is already on the user's phone** (§2, A-M1). A Mailcow user can run the Gmail app today, as a polled IMAP account losing even the Gmailify extras. Moov wins on what Gmail-over-IMAP cannot give: real push, server-side snooze/mute/schedule, Sieve filters and vacation, server full-text search, per-domain branding, and sign-in with no server fields.
2. **Sign-in is one field, then the host's own page** (A-M2; §10). Gmail needs a provider list to be "automatic"; Moov knows its provider. From the address's domain the app resolves the Moov host, never shows host, port or security type, and never touches the mailbox password: the server already mints the Mailcow app password after its own IMAP validation (ADR-001), so the phone stores only a session token in the Keychain / Keystore (§15.9).
3. **TLS only.** Gmail's downgrade to Security type → None exists for compatibility with old providers; the reason is not a Google business artifact, so Moov diverges — no continue-anyway button. The certificate errors are adopted *by name* (expired, changed, hostname mismatch, not found), with a share-with-your-administrator equivalent of More info → Share (§10.7).
4. **Named, actionable errors written for Mailcow**: wrong password, mailbox suspended or read-only (states Moov already has), server unreachable — Gmail's pattern is an exact error name plus the next step (§10.8).
5. **Skeleton fixed by the evidence** (§3): search bar at the top with the **account avatar inside it, on the right**; drawer on the left with folders/labels, Snoozed, Scheduled, All mail, Spam, Trash, Manage subscriptions; **Compose as a floating button, bottom right**; no bottom bar (A-M4).
6. **Multiple accounts as in Gmail** (§11): the avatar is the only switcher and the "Add another account" entry; **All inboxes** in the drawer, designed into the client data model from the start (a user may hold mailboxes on several Mailcow domains); "Remove from this device" is local and must erase that account's data from the device.
7. **Swipes** (A-M3; §5): two configurable swipes from {Archive, Delete, Read/Unread, Move to, Snooze, Mute, None}, Archive on both sides by default; the archive-vs-delete preference is CORE and governs the default swipe. **No verb exists only as a gesture**: each is an accessible action (VoiceOver rotor "Actions", TalkBack custom actions) and an item in the message's overflow menu; swipes can be turned off.
8. **Selection**: tapping the avatar/initials selects, so does a long press; a contextual bar at the top; a default cap of 50 for "select all" (§4.1–4.3).
9. **Undo everywhere**: a snackbar for archive/delete/move/snooze, and undo send after sending. The server's existing undo-window executor serves both; the mobile window is unsourced, so it uses the account's preference (parity with the web).
10. **Schedule send with a 100 cap, and cancel returns to draft** — the same semantics as the web.
11. **Mobile signature per device with fallback to the account signature** (§8.6) — a new field in the server-side preferences; the vacation responder stays server-side (Sieve) and is editable from the app (§8.10).
12. **Images as in Gmail** (§16): shown by default through Moov's image proxy; ask-before-displaying per account (worth more on mobile data); revoke approvals; always ask on suspicion (failed authentication). Moov can show the "?" indicator **and** the SPF/DKIM details on both platforms, iOS included, where Gmail cannot.
13. **The reader**: reply / reply all / forward at the foot of the message; auto-fit of desktop HTML; the three HTML layers kept. Natively, layer 3 (sandboxed iframe without scripts + CSP) becomes **a WebView with JavaScript disabled and no network access except the proxy** — to be designed, not ported. Links open in the system's in-app browser (Custom Tabs / SFSafariViewController) as an option, never inside the mail WebView.
14. **Attachments**: camera, photos and files from the OS; send while uploading; a clear size limit (Mailcow's) with a comprehensible error; no cloud-link fallback (Drive/Google Photos are OUT).
15. **Search** (§9): box at the top, suggestions, **chips** (Label, From, To, Attachment, Date, Is unread) that produce operators, typed operators through the existing parser, relevant/recent sort. Offline: search only what is synced, and say so.
16. **Offline per account** (§13): days of mail to sync, per-folder sync, attachments on Wi-Fi only, a mobile-data limit, a persistent outbox; the web client's IndexedDB + Outbox model is the contract to mirror.
17. **Notifications** (A-M5; §12): per account, All / None plus per folder; deterministic default = Inbox only (excluding Spam and folders filled by Sieve rules). On Android, one channel group per account and one channel per kind (new mail, snoozed mail returning, failed sends); sound and vibration live in the channel and Moov's settings link to it rather than duplicating it. Actions: Archive-or-Delete (configurable, as Gmail), inline Reply and Mark as read; write actions require unlock and respect hidden sensitive content on the lock screen. Group by account and conversation, updating rather than stacking; the badge counts unread mail in notified folders.
18. **Real push from the server**: the server's IMAP NOTIFY watcher feeds a relay to FCM high priority / APNs with a visible alert. On iOS neither silent push nor Background App Refresh is dependable; a `mutable-content` push with a Notification Service Extension fills in sender and subject within the ~30 s budget, which lets the payload that crosses Apple's and Google's infrastructure stay opaque or encrypted (§12.13–12.14).
19. **Default mail app from day one**: Android intent filters for `SENDTO mailto` and `SEND` / `SEND_MULTIPLE`; on iOS, request the `com.apple.developer.mail-client` entitlement, whose requirements Moov meets. Share → Moov opens the composer with the attachment (§15.1–15.3).
20. **Settings in two levels** (§3.14, §14): per active account (the direction of the 2026 redesign), with a small device block — swipes, notification action, confirmations, theme, density. Each setting must be explicitly placed: server preferences or device.
21. **Administrative settings may stay on the web** in the first mobile release (A-M6; §14.2), without breaking parity.
22. **Biometric lock**: by the canon, defer to the OS (iOS "Lock or hide an app"). An optional own lock bound to a Keychain/Keystore key would be beyond Gmail and needs its own arbitration.
23. **Large screens**: list-detail with a **draggable divider** (parity with the web divider) and a compact↔expanded transition that preserves an open message; iPad split view as Mail. External keyboards use the same map as the web (c, r, a, f, e, #, s, m, !, j/k, Shift+i/u, Ctrl+Enter), from the same `event.code` table.
24. **OUT, confirmed for mobile**: categories, Priority/Important, Smart Reply/Compose, Proofread, AI Inbox, nudges, package tracking, RSVP from the list, confidential mode, Chat/Meet and the bottom bar, Drive/Google Photos, POP and Exchange. Report phishing is **not** OUT, but Gmail does not have it in the app either: SEC.

### 20.3 Corrections to 06 found by this pass

1. **Third-party "Send as" is staying.** 06 §2.11 recorded "third-party send-as retired January 2027". The live page (updated Dec. 16, 2026) now says Gmail "will no longer end support for the" Send-as feature for non-Gmail addresses; only Gmailify and POP-on-the-web are removed in January 2027 ([/17101213][w17101213]).
2. **Gmailify** closed to new setups in January 2026, not only at the 2027 removal ([/17101213][w17101213]; [/16604719][w16604719] phrases it as "after the first quarter of 2026").

## 21. Source index

All retrieved 2026-12-19. The link definitions below resolve every label used above; they are visible in the Markdown source, while rendered views show the links inline.

<!-- Gmail Help, Android variants -->

[a6562]: https://support.google.com/mail/answer/6562?hl=en&co=GENIE.Platform%3DAndroid
[a6078445]: https://support.google.com/mail/answer/6078445?hl=en&co=GENIE.Platform%3DAndroid
[a1075549]: https://support.google.com/mail/answer/1075549?hl=en&co=GENIE.Platform%3DAndroid
[a6383854]: https://support.google.com/mail/answer/6383854?hl=en&co=GENIE.Platform%3DAndroid
[a6185230]: https://support.google.com/mail/answer/6185230?hl=en&co=GENIE.Platform%3DAndroid
[a145919]: https://support.google.com/mail/answer/145919?hl=en&co=GENIE.Platform%3DAndroid
[a5900]: https://support.google.com/mail/answer/5900?hl=en&co=GENIE.Platform%3DAndroid
[a25922]: https://support.google.com/mail/answer/25922?hl=en&co=GENIE.Platform%3DAndroid
[a8395]: https://support.google.com/mail/answer/8395?hl=en&co=GENIE.Platform%3DAndroid
[a6584]: https://support.google.com/mail/answer/6584?hl=en&co=GENIE.Platform%3DAndroid
[a6576]: https://support.google.com/mail/answer/6576?hl=en&co=GENIE.Platform%3DAndroid
[a7401]: https://support.google.com/mail/answer/7401?hl=en&co=GENIE.Platform%3DAndroid
[a7622010]: https://support.google.com/mail/answer/7622010?hl=en&co=GENIE.Platform%3DAndroid
[a3094499]: https://support.google.com/mail/answer/3094499?hl=en&co=GENIE.Platform%3DAndroid
[a180707]: https://support.google.com/mail/answer/180707?hl=en&co=GENIE.Platform%3DAndroid
[a17045408]: https://support.google.com/mail/answer/17045408?hl=en&co=GENIE.Platform%3DAndroid
[a2819488]: https://support.google.com/mail/answer/2819488?hl=en&co=GENIE.Platform%3DAndroid
[a138350]: https://support.google.com/mail/answer/138350?hl=en&co=GENIE.Platform%3DAndroid
[a7674059]: https://support.google.com/mail/answer/7674059?hl=en&co=GENIE.Platform%3DAndroid
[a7036019]: https://support.google.com/mail/answer/7036019?hl=en&co=GENIE.Platform%3DAndroid
[a10187263]: https://support.google.com/mail/answer/10187263?hl=en&co=GENIE.Platform%3DAndroid
[a15604322]: https://support.google.com/mail/answer/15604322?hl=en&co=GENIE.Platform%3DAndroid
[a6593]: https://support.google.com/mail/answer/6593?hl=en&co=GENIE.Platform%3DAndroid
[a118708]: https://support.google.com/mail/answer/118708?hl=en&co=GENIE.Platform%3DAndroid
[a9214606]: https://support.google.com/mail/answer/9214606?hl=en&co=GENIE.Platform%3DAndroid
[a15433283]: https://support.google.com/mail/answer/15433283?hl=en&co=GENIE.Platform%3DAndroid
[a5904]: https://support.google.com/mail/answer/5904?hl=en&co=GENIE.Platform%3DAndroid
[a6585]: https://support.google.com/mail/answer/6585?hl=en&co=GENIE.Platform%3DAndroid
[a30719]: https://support.google.com/mail/answer/30719?hl=en&co=GENIE.Platform%3DAndroid
[a8255]: https://support.google.com/mail/answer/8255?hl=en&co=GENIE.Platform%3DAndroid
[a1366858]: https://support.google.com/mail/answer/1366858?hl=en&co=GENIE.Platform%3DAndroid
[a16594169]: https://support.google.com/mail/answer/16594169?hl=en&co=GENIE.Platform%3DAndroid
[a8151]: https://support.google.com/mail/answer/8151?hl=en&co=GENIE.Platform%3DAndroid
[a186543]: https://support.google.com/mail/answer/186543?hl=en&co=GENIE.Platform%3DAndroid
[a6594]: https://support.google.com/mail/answer/6594?hl=en&co=GENIE.Platform%3DAndroid
[a9116836]: https://support.google.com/mail/answer/9116836?hl=en&co=GENIE.Platform%3DAndroid
[a29436]: https://support.google.com/mail/answer/29436?hl=en&co=GENIE.Platform%3DAndroid
[a11468381]: https://support.google.com/mail/answer/11468381?hl=en&co=GENIE.Platform%3DAndroid
[a1350419]: https://support.google.com/mail/answer/1350419?hl=en&co=GENIE.Platform%3DAndroid

<!-- Gmail Help, iOS variants -->

[i6562]: https://support.google.com/mail/answer/6562?hl=en&co=GENIE.Platform%3DiOS
[i6078445]: https://support.google.com/mail/answer/6078445?hl=en&co=GENIE.Platform%3DiOS
[i1075549]: https://support.google.com/mail/answer/1075549?hl=en&co=GENIE.Platform%3DiOS
[i6383854]: https://support.google.com/mail/answer/6383854?hl=en&co=GENIE.Platform%3DiOS
[i145919]: https://support.google.com/mail/answer/145919?hl=en&co=GENIE.Platform%3DiOS
[i5900]: https://support.google.com/mail/answer/5900?hl=en&co=GENIE.Platform%3DiOS
[i25922]: https://support.google.com/mail/answer/25922?hl=en&co=GENIE.Platform%3DiOS
[i8395]: https://support.google.com/mail/answer/8395?hl=en&co=GENIE.Platform%3DiOS
[i6584]: https://support.google.com/mail/answer/6584?hl=en&co=GENIE.Platform%3DiOS
[i6576]: https://support.google.com/mail/answer/6576?hl=en&co=GENIE.Platform%3DiOS
[i7622010]: https://support.google.com/mail/answer/7622010?hl=en&co=GENIE.Platform%3DiOS
[i3094499]: https://support.google.com/mail/answer/3094499?hl=en&co=GENIE.Platform%3DiOS
[i180707]: https://support.google.com/mail/answer/180707?hl=en&co=GENIE.Platform%3DiOS
[i17045408]: https://support.google.com/mail/answer/17045408?hl=en&co=GENIE.Platform%3DiOS
[i2819488]: https://support.google.com/mail/answer/2819488?hl=en&co=GENIE.Platform%3DiOS
[i7036019]: https://support.google.com/mail/answer/7036019?hl=en&co=GENIE.Platform%3DiOS
[i10187263]: https://support.google.com/mail/answer/10187263?hl=en&co=GENIE.Platform%3DiOS
[i6593]: https://support.google.com/mail/answer/6593?hl=en&co=GENIE.Platform%3DiOS
[i9214606]: https://support.google.com/mail/answer/9214606?hl=en&co=GENIE.Platform%3DiOS
[i30719]: https://support.google.com/mail/answer/30719?hl=en&co=GENIE.Platform%3DiOS
[i8255]: https://support.google.com/mail/answer/8255?hl=en&co=GENIE.Platform%3DiOS
[i1366858]: https://support.google.com/mail/answer/1366858?hl=en&co=GENIE.Platform%3DiOS
[i1350419]: https://support.google.com/mail/answer/1350419?hl=en&co=GENIE.Platform%3DiOS

<!-- Gmail Help, platform-neutral; Google Account, Workspace and Android Help -->

[w17101213]: https://support.google.com/mail/answer/17101213?hl=en
[w16604719]: https://support.google.com/mail/answer/16604719?hl=en
[w1306849]: https://support.google.com/mail/answer/1306849?hl=en
[w8253]: https://support.google.com/mail/answer/8253?hl=en
[w10079967]: https://support.google.com/mail/answer/10079967?hl=en
[w7240188]: https://support.google.com/mail/answer/7240188?hl=en
[acct185833]: https://support.google.com/accounts/answer/185833?hl=en
[acct16262222]: https://support.google.com/accounts/answer/16262222?hl=en
[ws9308767]: https://support.google.com/a/users/answer/9308767?hl=en
[ws7380041]: https://support.google.com/a/answer/7380041?hl=en
[and9079661]: https://support.google.com/android/answer/9079661?hl=en
[work9412194]: https://support.google.com/work/android/answer/9412194?hl=en

<!-- Google blogs -->

[wsu-ai-inbox]: https://workspaceupdates.googleblog.com/2026/10/gmails-ai-inbox-is-rolling-out-to-paid-Workspace-users.html
[wsu-dividers]: https://workspaceupdates.googleblog.com/2025/04/release-notes-04-25-2025.html
[gblog-2013]: https://gmail.googleblog.com/2013/03/swipe-between-messages-in-gmail-app-for.html

<!-- Platform mechanics (not Gmail canon) -->

[dev-canonical]: https://developer.android.com/develop/ui/compose/layouts/adaptive/canonical-layouts
[dev-snackbar]: https://developer.android.com/develop/ui/compose/components/snackbar
[dev-channels]: https://developer.android.com/develop/ui/views/notifications/channels
[dev-notifications]: https://developer.android.com/develop/ui/compose/notifications
[dev-intents]: https://developer.android.com/guide/components/intents-common
[dev-keystore]: https://developer.android.com/privacy-and-security/keystore
[fcm-priority]: https://firebase.google.com/docs/cloud-messaging/android/message-priority
[apple-bg]: https://developer.apple.com/documentation/usernotifications/pushing-background-updates-to-your-app
[apple-nse]: https://developer.apple.com/documentation/usernotifications/modifying-content-in-newly-delivered-notifications
[apple-actions]: https://developer.apple.com/documentation/usernotifications/declaring-your-actionable-notification-types
[apple-ts]: https://developer.apple.com/documentation/usernotifications/unnotificationinterruptionlevel/timesensitive
[apple-mailclient]: https://developer.apple.com/documentation/bundleresources/entitlements/com.apple.developer.mail-client
[apple-keychain]: https://developer.apple.com/documentation/security/keychain-services
[hig-lists]: https://developer.apple.com/tutorials/data/design/human-interface-guidelines/lists-and-tables.json
[hig-typography]: https://developer.apple.com/tutorials/data/design/human-interface-guidelines/typography.json
