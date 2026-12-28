import { expect, type Page, test } from "@playwright/test";

const date = (days: number) => new Date(Date.now() + days * 86_400_000).toISOString().slice(0, 10);

async function signIn(page: Page) {
  await page.goto("/login");
  await page.getByLabel("Email (local testing only)").fill(`e2e-${crypto.randomUUID()}@example.com`);
  await page.getByRole("button", { name: "Sign in without a password" }).click();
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
  const amounts = (await page.locator(".costs:not(.estimate) td").allTextContents()).map((t) => Math.round(Number(t.replace(/[^\d.]/g, "")) * 100));
  expect(amounts).toHaveLength(4);
  expect(amounts[0]! + amounts[1]!).toBe(amounts[2]);
  const budget = Number((await page.getByText(/^Left from your ₹/).textContent())!.replace(/[^\d]/g, ""));
  expect(Math.abs(amounts[2]! + amounts[3]! - budget * 100)).toBeLessThanOrEqual(50);
  await expect(page.getByText("Your budget of 5,000 USD was converted")).toBeVisible();
  await expect(page.locator(".estimate")).toContainText("Foodabout ₹4,500");
  await expect(page.locator(".estimate")).toContainText("Whole tripabout ₹");
  await expect(page.getByText("The supervisor agent chose these specialists: flights, hotels, weather, places.")).toBeVisible();
  await page.getByText(/other hotels?$/).click();
  for (const shown of await page.locator(".stub strong").allTextContents()) expect(shown).toMatch(/^₹/);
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

test("a plan is changed twice, an earlier version is opened, and one is approved", async ({ page }) => {
  await signIn(page);
  await page.getByLabel("Where to next?").fill(`3 days in Tokyo from Dhaka starting ${date(30)}`);
  await page.getByRole("button", { name: "Plan my trip" }).click();
  await expect(page.locator(".day")).toHaveCount(3);

  await page.getByLabel("Or ask for a change").fill("Make it 4 days");
  await page.getByRole("button", { name: "Change the plan" }).click();
  await expect(page.locator(".day")).toHaveCount(4);
  await expect(page.getByText("Days: 3 to 4")).toBeVisible();
  await expect(page.getByText("Flight home, ")).toHaveCount(1);
  await expect(page.locator(".day").last()).toContainText(/Flight home, [A-Z]{3} to [A-Z]{3}/);
  const items = await page.locator(".day li").count();

  await page.getByRole("button", { name: "A slower pace" }).click();
  await page.getByRole("button", { name: "Change the plan" }).click();
  await expect(page.getByLabel("Version")).toContainText("3: A slower pace");
  expect(await page.locator(".day li").count()).toBeLessThan(items);

  await page.getByLabel("Version").selectOption({ label: "2: Make it 4 days" });
  await expect(page.locator(".day li")).toHaveCount(items);
  await page.getByRole("button", { name: "Approve this plan" }).click();
  await expect(page.getByLabel("Version")).toContainText("2 (approved)");
  await page.reload();
  await expect(page.getByText("You approved this version")).toBeVisible();
  await expect(page.locator(".day li")).toHaveCount(items);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.getByRole("link", { name: "All trips" }).click();
  await expect(page.getByRole("link", { name: /4 days in Tokyo.*Approved/ })).toBeVisible();
  await page.getByRole("link", { name: "New trip" }).click();
  await expect(page.getByText("3 of 20 plans and changes used")).toBeVisible();
});

test("a change that is not about the trip leaves the plan alone", async ({ page }) => {
  await signIn(page);
  await page.getByLabel("Where to next?").fill(`2 days in Rome from Dhaka starting ${date(30)}`);
  await page.getByRole("button", { name: "Plan my trip" }).click();
  await expect(page.locator(".day")).toHaveCount(2);
  await page.getByLabel("Or ask for a change").fill("Write my homework");
  await page.getByRole("button", { name: "Change the plan" }).click();
  await expect(page.getByRole("alert")).toContainText("was not made");
  await expect(page.locator(".day")).toHaveCount(2);
  await expect(page.getByLabel("Or ask for a change")).toBeVisible();
});

test("preferences fill a gap, and a shared link works without an account", async ({ page, browser }) => {
  await signIn(page);
  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("link", { name: "Settings" }).click();
  await page.getByLabel("Home city").fill("Dhaka");
  await page.getByLabel("Pace").selectOption("Slow");
  await page.getByRole("button", { name: "Save preferences" }).click();
  await expect(page.getByRole("status")).toHaveText("Saved.");
  await page.getByRole("link", { name: "New trip" }).click();
  await page.getByLabel("Where to next?").fill(`3 days in Tokyo starting ${date(30)} with a budget of $4321`);
  await page.getByRole("button", { name: "Plan my trip" }).click();
  await expect(page.getByText("You leave from Dhaka, your saved home city.")).toBeVisible();
  await expect(page.locator(".day li")).toHaveCount(9); // a sight and lunch a day, two dinners and the flight home

  const download = page.waitForEvent("download");
  await page.getByRole("link", { name: "Add to calendar" }).click();
  expect((await download).suggestedFilename()).toBe("roamly-trip.ics");

  await page.getByRole("button", { name: "Create a share link" }).click();
  const link = await page.getByLabel(/Anyone with this link/).inputValue();
  const guest = await (await browser.newContext()).newPage();
  await guest.goto(link);
  await expect(guest.locator(".day")).toHaveCount(3);
  await expect(guest.getByRole("button")).toHaveCount(0);
  await expect(guest.getByText(/4,321|budget/i)).toHaveCount(0);
  await expect(guest.getByText("Dhaka")).toHaveCount(0);
  expect(await guest.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);

  await page.getByRole("button", { name: "Stop sharing" }).click();
  await expect(page.getByRole("button", { name: "Create a share link" })).toBeVisible();
  await guest.reload();
  await expect(guest.getByRole("alert")).toContainText("does not work any more");
});

test("each day has a map, and printing leaves the controls out", async ({ page }) => {
  // Sample places have no position, so this test gives them one. Map images are answered here, not by a real server.
  await page.route("**/api/trips/*", async (route) => {
    if (route.request().method() !== "GET") return route.continue();
    const response = await route.fetch();
    const body = await response.json();
    let n = 0;
    for (const d of body.plan?.plan.days ?? []) {
      for (const i of d.items) if (i.place) Object.assign(i.place, { lat: 35.68 + 0.01 * n, lon: 139.7 + 0.01 * n++, name: "<b>Place</b>" });
    }
    await route.fulfill({ response, json: body });
  });
  const referers: (string | undefined)[] = [];
  await page.route("https://tile.openstreetmap.org/**", async (route) => {
    referers.push((await route.request().allHeaders()).referer);
    await route.fulfill({ contentType: "image/svg+xml", body: '<svg xmlns="http://www.w3.org/2000/svg" width="256" height="256"/>' });
  });
  await signIn(page);
  await page.getByLabel("Where to next?").fill(`2 days in Tokyo from Dhaka starting ${date(30)}`);
  await page.getByRole("button", { name: "Plan my trip" }).click();
  await expect(page.locator(".pin")).toHaveText(["1", "2", "3"]);
  await expect(page.getByText("© OpenStreetMap contributors")).toBeVisible();
  await expect.poll(() => referers.length).toBeGreaterThan(0);
  expect(new Set(referers)).toEqual(new Set([new URL(page.url()).origin + "/"]));
  await page.locator(".pin").last().click();
  await expect(page.locator(".leaflet-popup-content")).toHaveText("<b>Place</b>");
  await page.locator(".map-section .idea").nth(1).click();
  await expect(page.locator(".pin")).toHaveCount(3);

  await page.emulateMedia({ media: "print" });
  await expect(page.locator(".day")).toHaveCount(2);
  for (const hidden of [".map", ".parts", ".take", ".decide", ".bar"]) await expect(page.locator(hidden)).toBeHidden();
});

test("a plan with only test hotels says that the rest is real", async ({ page }) => {
  await signIn(page);
  await page.route(/\/api\/trips\/[\w-]+$/, async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    if (body.plan) body.plan.plan.sources = [{ name: "Google Flights via SerpApi" }, { name: "Nuitee (test data)" }].map((s) => ({ ...s, url: "", checked_at: new Date().toISOString() }));
    await route.fulfill({ response, json: body });
  });
  await page.getByLabel("Where to next?").fill(`2 days in Tokyo from Dhaka starting ${date(30)}`);
  await page.getByRole("button", { name: "Plan my trip" }).click();
  await expect(page.getByRole("note")).toHaveText(/^The hotels and their prices are test data.*Do not book a hotel/);
});
