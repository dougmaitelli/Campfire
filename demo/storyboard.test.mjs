import assert from "node:assert/strict";
import { test } from "node:test";
import storyboard from "./storyboard.cjs";

function draft() {
  return {
    ...storyboard,
    chapters: storyboard.chapters.map((c) => ({ ...c })),
    cuts: structuredClone(storyboard.cuts),
  };
}

test("Ember Crackle cuts land on the nearest frame regardless of cue order", () => {
  const s = draft();
  const cut = s.cuts["ember-crackle"];
  cut.cues = Object.fromEntries(Object.entries(cut.cues).reverse());
  for (const { at, id } of s.timeline("ember-crackle")) {
    assert.ok(Math.abs(at - cut.cues[id]) <= 0.5 / s.fps);
    assert.equal(at, Math.round(at * s.fps) / s.fps);
  }
});

test("removed or misspelled chapter transients cannot shift the next shot", () => {
  const s = draft();
  const { cues } = s.cuts["ember-crackle"];
  cues.credits = cues.end;
  assert.throws(
    () => s.timeline("ember-crackle"),
    /Extra ember-crackle cue: credits/,
  );
  delete cues.end;
  assert.throws(
    () => s.timeline("ember-crackle"),
    /Invalid ember-crackle cue: end/,
  );
});

test("cuts must leave each shot and the end card visible", () => {
  const s = draft();
  s.chapters[1].bar = s.chapters[2].bar;
  assert.throws(() => s.timeline("default"), /Out-of-sequence default cue/);
  const { duration, cues } = s.cuts["ember-crackle"];
  cues.end = duration;
  assert.throws(
    () => s.timeline("ember-crackle"),
    /Out-of-sequence ember-crackle cue: end/,
  );
  cues.end = cues.status + 0.001;
  assert.throws(
    () => s.timeline("ember-crackle"),
    /Out-of-sequence ember-crackle cue: end/,
  );
});
