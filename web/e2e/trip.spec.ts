import { expect, type Page, test } from "@playwright/test";

const date = (days: number) => new Date(Date.now() + days * 86_400_000).toISOString().slice(0, 10);

async function signIn(page: Page) {
  await page.goto("/");
  await page.getByLabel("Email (local testing only)").fill(`e2e-${crypto.randomUUID()}@example.com`);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Where to next?" })).toBeVisible();
}

test("a request becomes a saved plan that survives a reload", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("console", (m) => m.type() === "error" && !m.text().includes("401") && errors.push(m.text()));
  await signIn(page);
  await page.getByLabel("Where to next?").fill(`3 days in Tokyo from Dhaka starting ${date(30)} with a budget of $5000`);
  await page.getByRole("button", { name: "Plan my trip" }).click();

  await expect(page.getByRole("heading", { name: "3 days in Tokyo" })).toBeVisible();
  await expect(page.getByRole("note")).toContainText("sample data");
  await expect(page.locator(".day")).toHaveCount(3);
  await expect(page.getByRole("heading", { name: "Hotel", exact: true })).toBeVisible();
  const amounts = (await page.locator(".costs td").allTextContents()).map((t) => Math.round(Number(t.replace(/[^\d.]/g, "")) * 100));
  expect(amounts).toHaveLength(4);
  expect(amounts[0]! + amounts[1]!).toBe(amounts[2]);
  expect(amounts[2]! + amounts[3]!).toBe(500_000);
  await page.reload();
  await expect(page.locator(".day")).toHaveCount(3);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect(errors).toEqual([]);

  await page.getByRole("link", { name: "All trips" }).click();
  await expect(page.getByRole("link", { name: /3 days in Tokyo.*Plan ready/ })).toBeVisible();
});

test("a missing date is asked for, also after a reload", async ({ page }) => {
  await signIn(page);
  await page.getByLabel("Where to next?").fill("5 days Dubai trip from Dhaka with flights");
  await page.getByRole("button", { name: "Plan my trip" }).click();
  await expect(page.getByText("what date does the trip start")).toBeVisible();
  await page.reload();
  await page.getByLabel(/what date does the trip start/).fill(date(40));
  await page.getByRole("button", { name: "Continue" }).click();
  await expect(page.locator(".day")).toHaveCount(5);
});

test("another person cannot open the trip", async ({ page, browser }) => {
  await signIn(page);
  await page.getByLabel("Where to next?").fill("trip to Oslo");
  await page.getByRole("button", { name: "Plan my trip" }).click();
  await page.waitForURL("**/trips/*");
  const other = await (await browser.newContext()).newPage();
  await signIn(other);
  await other.goto(page.url());
  await expect(other.getByRole("alert")).toHaveText("Not found.");
});
