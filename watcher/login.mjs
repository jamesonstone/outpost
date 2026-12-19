import { dashboardURL } from './dashboard.mjs';

export async function signIn(page, user, password) {
  const origin = 'https://www.fedex.com';
  await page.goto(origin + '/secure-login/en-us/#/login-credentials?redirectUrl=' + dashboardURL,
    { waitUntil: 'domcontentloaded' });
  const login = page.getByRole('textbox', { name: 'User ID', exact: true });
  // A valid in-memory session can redirect straight to the dashboard.
  await login.or(page.locator('[id=dashboardTile]').filter({ hasText: /INBOUND/i })).first().waitFor();
  if (page.url().startsWith(dashboardURL)) return;
  const reject = page.getByRole('button', { name: 'REJECT OPTIONAL COOKIES' });
  if (await reject.isVisible()) await reject.click();
  const checkLogin = () => {
    const url = new URL(page.url());
    if (url.origin !== origin || url.pathname !== '/secure-login/en-us/') throw new Error('Unexpected login');
  };
  checkLogin();
  await login.fill(user);
  checkLogin();
  await page.locator('input[type=password]').fill(password);
  checkLogin();
  await page.getByRole('button', { name: 'LOG IN', exact: true }).click();
  // A challenge or expired session stops the process. Never retry credentials.
  await page.waitForURL(url => url.origin === origin && url.pathname === '/fedextracking/',
    { waitUntil: 'domcontentloaded', timeout: 60000 });
}
