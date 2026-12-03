-- 23 - Mobile-app test cases (v0.73.0).
--
-- A QA case of level MOB (Android or iOS, run by Appium outside the Playwright executor) is listed
-- and counted like any other and never planned for a staging create. A database that already
-- exists keeps the regexp 16-qa-catalog.sql first declared, so the level is ALTERed here; the list
-- is the whole vocabulary, the same set as qaLevels in qacatalog.go. ALTER is idempotent.
ALTER PROPERTY QaCase.level REGEXP 'API|GQL|WEB|E2E|MOB';
