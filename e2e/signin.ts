import { expect, type Page } from "@playwright/test";
import { signInLink } from "./cli";
import { hubURL } from "./hub";

/**
 * Signs this browser in as the hub's owner, the way a person does: opens a link from
 * `hitokoma login` and presses its button.
 */
export async function signIn(page: Page) {
  await page.goto(signInLink());
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.waitForURL(`${hubURL}/`);
  await expect(page.getByRole("button", { name: "Sign out" })).toBeVisible();
}
