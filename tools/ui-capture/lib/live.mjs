// Opens a live Studio read-only. The password comes from the environment variable UIC_PASSWORD and is never written anywhere.
export async function signIn(page, base) {
  await page.goto(base); await page.waitForTimeout(1500);
  const pw = page.locator('#login-password');
  if (await pw.count()) { await pw.fill(process.env.UIC_PASSWORD || ''); await pw.press('Enter'); await page.waitForTimeout(2500); }
}
