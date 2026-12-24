import { JobStatus, JobStep, JobType } from "../web/src/contracts/domains";
import { jobFixture, mockJobActivity } from "./jobFixtures";
import {
  test,
  expect,
  screenshot,
  seedServerIDs,
  seedSparkIDs,
} from "./fixtures";
import {
  login,
  openServerActions,
  openServerOperations,
  openServerJob,
} from "./screens";

function transferFixture(status: JobStatus = JobStatus.Running) {
  return jobFixture({
    id: "current-transfer",
    type: JobType.Transfer,
    status,
    step: JobStep.Copying,
    source_server_id: seedServerIDs.creative,
    target_server_id: seedServerIDs.creative,
    source_name: "Creative",
    target_name: "Creative",
    can_retry: status === JobStatus.Failed,
  });
}
const transfer = transferFixture();

test("transfer history shows copy progress and cancellation on desktop and mobile", async ({
  page,
}) => {
  await login(page);
  let current = { ...transfer };
  const completed = {
    ...transfer,
    id: "completed-transfer",
    source_spark_id: seedSparkIDs.america,
    target_spark_id: seedSparkIDs.europe,
    source_spark_name: "America",
    target_spark_name: "Europe",
    status: JobStatus.Completed,
    can_cancel: false,
    transferred_bytes: transfer.total_bytes,
  };
  await mockJobActivity(page, seedServerIDs.creative, () => [
    current,
    completed,
  ]);
  await page.route("**/api/v1/jobs/current-transfer/cancel", async (route) => {
    expect(route.request().method()).toBe("POST");
    current = {
      ...current,
      status: JobStatus.Cancelled,
      can_cancel: false,
    };
    await route.fulfill({ status: 202, json: current });
  });
  const activity = await openServerOperations(page, "Creative");
  await expect(
    activity.getByRole("row", {
      name: "Transfer completed-transfer",
      exact: true,
    }),
  ).toContainText("Complete");
  const drawer = await openServerJob(page, seedServerIDs.creative, current.id);
  const active = drawer.getByRole("row", {
    name: "Transfer current-transfer",
    exact: true,
  });
  const progress = active.getByRole("progressbar", {
    name: "Archive bytes copied",
    exact: true,
  });
  await expect(progress).toHaveAttribute(
    "value",
    String(transfer.transferred_bytes),
  );
  await expect(progress).toHaveAttribute("max", String(transfer.total_bytes));
  await expect(progress).toHaveAttribute(
    "aria-valuetext",
    "Archive bytes copied: 384 MiB / 1 GiB",
  );
  await screenshot(page, "server-transfer-history.png", drawer);
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(progress).toBeVisible();
  await active.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(active).toContainText("Cancelled");
  await expect(active.getByRole("progressbar")).toHaveCount(0);
  await expect(active.getByRole("button")).toHaveCount(0);
  await expect(drawer.getByRole("progressbar")).toHaveCount(0);
});

test("failed transfer history allows retry without losing its copy progress", async ({
  page,
}) => {
  await login(page);
  let current = {
    ...transferFixture(JobStatus.Failed),
    error: "Destination Spark disconnected. Retry to continue copying.",
  };
  await mockJobActivity(page, seedServerIDs.creative, () => [current]);
  await page.route("**/api/v1/jobs/current-transfer/retry", async (route) => {
    expect(route.request().method()).toBe("POST");
    current = {
      ...current,
      status: JobStatus.Running,
      can_retry: false,
      error: "",
    };
    await route.fulfill({ status: 202, json: current });
  });
  const drawer = await openServerJob(page, seedServerIDs.creative, current.id);
  const active = drawer.getByRole("row", {
    name: "Transfer current-transfer",
    exact: true,
  });
  await expect(active.getByRole("alert")).toHaveText(current.error);
  await expect(active.getByRole("progressbar")).toHaveCount(0);
  await page.setViewportSize({ width: 390, height: 844 });
  await screenshot(page, "server-transfer-failed-mobile.png", drawer);
  await active.getByRole("button", { name: "Try again", exact: true }).click();
  await expect(active).toContainText("Copying files");
  await expect(active.getByRole("alert")).toHaveCount(0);
  await expect(active.getByRole("progressbar")).toHaveAttribute(
    "value",
    String(transfer.transferred_bytes),
  );
  await expect(
    active.getByRole("button", { name: "Cancel", exact: true }),
  ).toBeEnabled();
});

test("starting a transfer opens the server Operations history", async ({
  page,
}) => {
  await login(page);
  let started = false;
  await page.route("**/api/v1/servers/creative/transfers", async (route) => {
    expect(route.request().method()).toBe("POST");
    expect(route.request().postDataJSON()).toMatchObject({
      target_spark_id: seedSparkIDs.america,
    });
    started = true;
    await route.fulfill({
      status: 202,
      json: transferFixture(JobStatus.Pending),
    });
  });
  await mockJobActivity(page, seedServerIDs.creative, () =>
    started ? [transferFixture(JobStatus.Pending)] : [],
  );
  const menu = await openServerActions(page, "Creative");
  await menu.getByRole("menuitem", { name: "Transfer", exact: true }).click();
  const transferDrawer = page.getByRole("dialog", {
    name: "Transfer Creative",
    exact: true,
  });
  await expect(
    transferDrawer.getByRole("heading", {
      name: "Transfer history",
      exact: true,
    }),
  ).toHaveCount(0);
  await transferDrawer
    .getByRole("combobox", { name: "Destination Spark", exact: true })
    .click();
  await page.getByRole("option", { name: "America", exact: true }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  await screenshot(
    page,
    "server-transfer-destination-mobile.png",
    transferDrawer,
  );
  await transferDrawer
    .getByRole("button", { name: "Transfer server", exact: true })
    .click();
  await expect(transferDrawer).toHaveCount(0);
  await expect(page).toHaveURL(
    /#servers\/creative\/activity\?kind=operations$/,
  );
  await expect(
    page.getByRole("region", { name: "Activity", exact: true }),
  ).toContainText("Pending");
  const details = await openServerJob(
    page,
    seedServerIDs.creative,
    "current-transfer",
  );
  await expect(
    details.getByRole("row", {
      name: "Transfer current-transfer",
      exact: true,
    }),
  ).toContainText("Pending");
});
