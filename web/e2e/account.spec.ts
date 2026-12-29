import { expect, type Page, test } from "@playwright/test";

const PASSWORD = "tulip orbit canal";
const date = (days: number) => new Date(Date.now() + days * 86_400_000).toISOString().slice(0, 10);

/** Reads the newest link from the emails that a local copy keeps instead of sending. */
async function emailed(page: Page, email: string, purpose: "confirm" | "reset") {
  const { emails } = await (await page.request.get(`/api/dev/mail?to=${encodeURIComponent(email)}`)).json();
  const link = new URL(emails.find((m: { link: string }) => m.link.includes(`/${purpose}#`)).link);
  return link.pathname + link.hash;
}

async function signUp(page: Page) {
  const email = `e2e-${crypto.randomUUID()}@example.com`;
  await page.getByLabel("Name").fill("Asha Rao");
  await page.getByLabel("Email", { exact: true }).fill(email);
  await page.getByLabel("Password", { exact: true }).fill(PASSWORD);
  await page.getByRole("button", { name: "Create account" }).click();
  await expect(page.getByRole("heading", { name: "Where to next?" })).toBeVisible();
  return email;
}

async function logOut(page: Page) {
  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("button", { name: "Log out", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Say where. Get the whole trip." })).toBeVisible();
}

async function logIn(page: Page, email: string, password: string) {
  await page.getByLabel("Email", { exact: true }).fill(email);
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByRole("button", { name: "Log in" }).click();
}

test("a trip written on the first page is planned after signing up", async ({ page }) => {
  await page.goto("/");
  await page.getByLabel("Describe your trip").fill("A trip to Tokyo");
  await page.getByRole("button", { name: "Add details" }).click();
  await page.getByLabel("Leaving from").fill("Delhi");
  await page.getByLabel("First day").fill(date(30));
  await page.getByLabel("Days").fill("3");
  await page.getByLabel("Budget").fill("4000");
  await page.getByLabel("Currency").selectOption("USD");
  await page.getByRole("button", { name: "Plan my trip" }).click();
  await signUp(page);
  await expect(page.getByLabel("Where to next?")).toHaveValue(`A trip to Tokyo. From Delhi. Starting ${date(30)}. 3 days. Budget $4000.`);
  await page.getByRole("button", { name: "Plan my trip" }).click();
  await expect(page.locator(".day")).toHaveCount(3);
  await expect(page.getByText(/Left from your ₹[\d,]+ budget/)).toBeVisible();
  await page.getByRole("link", { name: "New trip" }).click();
  await expect(page.getByLabel("Where to next?")).toHaveValue("");
  await expect(page.getByText("1 of 3 plans and changes used")).toBeVisible();
});

test("the privacy page opens from the first page without an account", async ({ page }) => {
  await page.goto("/");
  await page.getByRole("link", { name: "Privacy" }).click();
  await expect(page.getByRole("heading", { name: "Who else sees it" })).toBeVisible();
  await page.reload();
  await expect(page.getByRole("heading", { name: "Who else sees it" })).toBeVisible();
});

test("the email is confirmed after logging in, and a forgotten password is replaced", async ({ page }) => {
  await page.goto("/signup");
  const email = await signUp(page);
  await expect(page.getByText(`Open the link sent to ${email}`)).toBeVisible();
  await logOut(page);

  await page.goto(await emailed(page, email, "confirm"));
  await logIn(page, email, "not the password");
  await expect(page.getByRole("alert")).toHaveText("That email and password do not match.");
  await logIn(page, email, PASSWORD);
  await expect(page.getByRole("heading", { name: "Your email is confirmed" })).toBeVisible();
  await page.getByRole("link", { name: "Plan a trip" }).click();
  await expect(page.getByText("0 of 20 plans and changes used")).toBeVisible();
  await expect(page.getByText("Open the link sent to")).toHaveCount(0);
  await logOut(page);

  await page.getByRole("link", { name: "Log in" }).click();
  await page.getByRole("link", { name: "Forgot your password?" }).click();
  await expect(page.getByRole("heading", { name: "Forgot your password?" })).toBeVisible();
  await page.getByLabel("Email").fill(email);
  await page.getByRole("button", { name: "Send the link" }).click();
  await expect(page.getByRole("heading", { name: "Check your email" })).toBeVisible();
  await page.goto(await emailed(page, email, "reset"));
  await page.getByLabel("New password").fill("password123");
  await page.getByRole("button", { name: "Save and log in" }).click();
  await expect(page.getByRole("alert")).toContainText("easy to guess");
  await page.getByLabel("New password").fill("quiet maple rocket");
  await page.getByRole("button", { name: "Save and log in" }).click();
  await expect(page.getByRole("heading", { name: "Where to next?" })).toBeVisible();
  await logOut(page);
  await page.goto("/login");
  await logIn(page, email, "quiet maple rocket");
  await expect(page.getByRole("heading", { name: "Where to next?" })).toBeVisible();
});

test("settings change the name, password and colours, and delete the account", async ({ page }) => {
  await page.goto("/settings"); // a page behind the sign-in opens after it
  await expect(page.getByRole("heading", { name: "Log in" })).toBeVisible();
  await page.getByRole("link", { name: "Create an account" }).click();
  const email = `e2e-${crypto.randomUUID()}@example.com`;
  await page.getByLabel("Name").fill("Asha");
  await page.getByLabel("Email", { exact: true }).fill(email);
  await page.getByLabel("Password", { exact: true }).fill(PASSWORD);
  await page.getByRole("button", { name: "Create account" }).click();
  await expect(page.getByRole("heading", { name: "Settings" })).toBeVisible();

  await page.getByLabel("Name").fill("Asha Rao");
  await page.getByRole("button", { name: "Save name" }).click();
  await expect(page.getByText("Name saved.")).toBeVisible();
  await page.getByLabel("Current password").fill("wrong");
  await page.getByLabel("New password").fill("quiet maple rocket");
  await page.getByRole("button", { name: "Change password" }).click();
  await expect(page.getByRole("alert")).toHaveText("That is not your current password.");
  await page.getByLabel("Current password").fill(PASSWORD);
  await page.getByRole("button", { name: "Change password" }).click();
  await expect(page.getByText("Password saved.")).toBeVisible();

  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("radio", { name: "Dark" }).check({ force: true });
  await page.reload();
  expect(await page.evaluate(() => getComputedStyle(document.documentElement).colorScheme)).toBe("dark");
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);

  await page.getByRole("button", { name: "Delete my account" }).click();
  await page.getByLabel("Your password").fill("quiet maple rocket");
  await page.getByRole("button", { name: "Delete everything" }).click();
  await expect(page.getByRole("heading", { name: "Say where. Get the whole trip." })).toBeVisible();
  await page.goto("/login");
  await logIn(page, email, "quiet maple rocket");
  await expect(page.getByRole("alert")).toHaveText("That email and password do not match.");
});

test("a page asks to log in again when the session has ended", async ({ page, context }) => {
  await page.goto("/signup");
  const email = await signUp(page);
  await page.waitForLoadState("networkidle"); // a request that is still running would already end the session
  await context.clearCookies();
  await page.getByRole("link", { name: "Trips" }).click();
  await expect(page.getByRole("heading", { name: "Log in" })).toBeVisible();
  await logIn(page, email, PASSWORD);
  await expect(page.getByRole("heading", { name: "Your trips" })).toBeVisible();
});

test("a trip is found, filtered and deleted", async ({ page }) => {
  await page.goto("/signup");
  await signUp(page);
  await page.getByLabel("Where to next?").fill(`2 days in Rome from Delhi starting ${date(30)}`);
  await page.getByRole("button", { name: "Plan my trip" }).click();
  await expect(page.locator(".day")).toHaveCount(2);
  await page.getByRole("link", { name: "All trips" }).click();
  await expect(page.locator(".card")).toHaveCount(1);
  await page.getByLabel("Search your trips").fill("tokyo");
  await expect(page.getByText("No trip matches.")).toBeVisible();
  await page.getByLabel("Search your trips").fill("rome");
  await page.getByRole("button", { name: "Plan ready" }).click();
  await page.locator(".card").click();
  await page.getByRole("button", { name: "Delete trip" }).click();
  await page.getByRole("button", { name: "Keep it" }).click();
  await expect(page.locator(".day")).toHaveCount(2);
  await page.getByRole("button", { name: "Delete trip" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Delete trip" }).click();
  await expect(page.getByText("Plans you make are saved here.")).toBeVisible();
});

test("logging in waits for a site that is asleep", async ({ page }) => {
  await page.goto("/signup");
  const email = await signUp(page);
  await logOut(page);
  await page.goto("/login");
  let asleep = true;
  const host = { status: 502, contentType: "text/html", body: "<title>502</title>" };
  await page.route(/\/(api\/auth\/login|readyz)$/, (route) => (asleep ? route.fulfill(host) : route.continue()));
  await logIn(page, email, PASSWORD);
  await expect(page.getByText("Roamly is waking up.")).toBeVisible();
  await expect(page.getByRole("alert")).toHaveCount(0);
  asleep = false;
  await expect(page.getByRole("heading", { name: "Where to next?" })).toBeVisible();
  await expect(page.getByText("Roamly is waking up.")).toHaveCount(0);

  // A trip that may have arrived is not sent twice.
  let sent = 0;
  await page.route(/\/api\/trips$/, (route) => (route.request().method() === "POST" ? (sent++, route.fulfill(host)) : route.continue()));
  await page.getByLabel("Where to next?").fill(`3 days in Tokyo from Delhi starting ${date(30)}`);
  await page.getByRole("button", { name: "Plan my trip" }).click();
  await expect(page.getByText("Check if it worked")).toBeVisible();
  expect(sent).toBe(1);
});
