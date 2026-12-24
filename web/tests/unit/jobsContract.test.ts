import { readFileSync } from "node:fs";
import { expect, expectTypeOf, test } from "vitest";
import statuses from "../../../backend/internal/campfire/api/testdata/job_statuses.json";
import jobs from "../../../backend/internal/campfire/api/testdata/jobs.json";
import { jobStatusLabels } from "../../src/components/jobs/jobLabels";
import { JobStatus, JobStep, JobType } from "../../src/contracts/domains";
import type { ServerJob } from "../../src/contracts/jobs";
import { isEnumValue } from "../../src/utils/validation";

test("public job samples match ServerJob without private checkpoint fields", () => {
  for (const job of jobs) {
    const { type, status, step } = job;
    if (
      !isEnumValue(JobType, type) ||
      !isEnumValue(JobStatus, status) ||
      !isEnumValue(JobStep, step)
    ) {
      throw new Error(`Invalid job domain value in ${job.id}`);
    }
    const sample = { ...job, type, status, step };

    // Compare in both directions: optional or nullable fields would also
    // accept a sample that always supplies a concrete value.
    type Sample = typeof sample;
    type WireJob = { [K in keyof Sample]: Sample[K] };
    expectTypeOf<WireJob>().toMatchTypeOf<ServerJob>();
    expectTypeOf<ServerJob>().toMatchTypeOf<WireJob>();
    expectTypeOf<keyof WireJob>().toEqualTypeOf<keyof ServerJob>();

    for (const key of ["data", "attempt", "digest"]) {
      expect(sample).not.toHaveProperty(key);
    }
  }

  expect(jobs).toContainEqual(
    expect.objectContaining({
      target_name: "deleted-server",
      target_spark_name: "deleted-spark",
      finished_at: 110,
      waiting_for_sparks: [],
    }),
  );
  expect(jobs).toContainEqual(
    expect.objectContaining({
      finished_at: null,
      error: "",
      waiting_for_sparks: ["east", "west"],
    }),
  );
});

test("job status filters match model constants, UI labels and API documentation", () => {
  const expected = [...statuses].sort();
  expect(Object.values(JobStatus).sort()).toEqual(expected);
  expect(Object.keys(jobStatusLabels).sort()).toEqual(expected);

  // Enumerate declarations, not a hand-picked list that can miss a new constant.
  const model = readFileSync("../backend/internal/shared/model/job.go", "utf8");
  const declared = Array.from(
    model.matchAll(/^\s*(?:const\s+)?\w+\s+JobStatus\s*=\s*"([^"]+)"/gm),
    (match) => match[1],
  );
  expect(declared.sort()).toEqual(expected);

  const docs = readFileSync("../docs/api/automation.md", "utf8");
  const sentence = docs.match(/Possible job statuses are ([^.]+)\./)?.[1] ?? "";
  const documented = Array.from(
    sentence.matchAll(/`([^`]+)`/g),
    (match) => match[1],
  );
  expect(documented.sort()).toEqual(expected);
});
