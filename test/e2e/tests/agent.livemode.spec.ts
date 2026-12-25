import { test, expect } from '@playwright/test';
import { publishFixtureReview } from './helpers';
import {
  clearAllLivePins,
  enterPinMode,
  exitPinMode,
  getIframe,
  openPinComposer,
  seedLivePin,
  setIframeRoute,
  waitForAgentReady,
} from './livemode-helpers';

// Tests for the in-iframe hunkyard-agent.js — boot signal, origin guard, mode flip,
// hover overlay, click capture/suppression, selection emission, screenshot
// fallback, focus-state, ancestor menu, and the agent-error toast surface.
//
// Selectors reflect the actual production DOM (frontend/hunkyard-agent.js +
// frontend/live-mode.js). The original Phase F skeletons targeted a wrapper
// (iframe.hunkyard-live-iframe-frame) instead of the iframe itself
// (#hunkyardLiveIframe); we use the helpers' getIframe() throughout.

test.describe('live-mode agent — boot + handshake', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('agent posts agent-ready on boot', async ({ page }) => {
    await waitForAgentReady(page);
    // Agent-ready in the chrome's message log; chrome unlocks the Pin button.
    await expect(page.locator('#liveModeToggle button[data-mode="pin"]')).toBeEnabled();
  });

  test('agent rejects inbound messages from a foreign origin', async ({ page }) => {
    // hunkyard-agent.js validates ev.origin === expectedApiOrigin and ev.source
    // === window.parent. We can't actually post from a foreign origin in a
    // single-page test, but we can post from the iframe's own window — that
    // fails the source check (parent !== self) and must be ignored.
    await waitForAgentReady(page);
    const iframe = getIframe(page);
    // Capture mode before, post a foreign-source set-mode, verify mode unchanged.
    // Live mode defaults to Comment (pin); a dropped message must not flip it.
    await iframe.locator('body').evaluate(() => {
      // Posting to self bypasses the parent-source guard and should be dropped.
      window.postMessage({ type: 'set-mode', value: 'navigate' }, '*');
    });
    // Allow a microtask flush; mode must remain 'pin'.
    await expect.poll(
      () => iframe.locator('body').evaluate(() => {
        return (window as unknown as { __hunkyardAgentState?: { mode?: string } })
          .__hunkyardAgentState?.mode ?? 'unknown';
      }),
    ).toBe('pin');
  });

  test('agent posts to the verified API origin, not "*"', async ({ page }) => {
    // The chrome lives at one origin (#hunkyardLiveIframe parent); the proxied
    // upstream lives at a different one. The agent reads the API origin from
    // its own <script src=...> URL. We assert that __hunkyardAgentState reflects
    // an expectedApiOrigin equal to the chrome's origin (not "*", not null).
    await waitForAgentReady(page);
    const apiOrigin = await getIframe(page).locator('body').evaluate(() => {
      return (window as unknown as { __hunkyardAgentState?: { expectedApiOrigin?: string } })
        .__hunkyardAgentState?.expectedApiOrigin ?? null;
    });
    const chromeOrigin = new URL(page.url()).origin;
    expect(apiOrigin).toBe(chromeOrigin);
  });

  test('agent flips internal mode on set-mode pin', async ({ page }) => {
    await waitForAgentReady(page);
    await enterPinMode(page);
    // Chrome's toolbar click postMessages set-mode to the iframe; the agent
    // updates its own state. Verify the *agent* (not just the chrome) saw it.
    await expect.poll(
      () => getIframe(page).locator('body').evaluate(() => {
        return (window as unknown as { __hunkyardAgentState?: { mode?: string } })
          .__hunkyardAgentState?.mode;
      }),
    ).toBe('pin');
  });

  test('P toggles Comment mode while the iframe owns focus', async ({ page }) => {
    await waitForAgentReady(page);
    // Start from Browse so P has something to flip into Comment.
    await page.locator('#liveModeToggle button[data-mode="navigate"]').click();
    await expect(page.locator('#liveModeToggle button[data-mode="navigate"]')).toHaveClass(/active/);
    const target = getIframe(page).locator('#primary-btn');
    await target.focus();
    await target.press('p');
    await expect(page.locator('#liveModeToggle button[data-mode="pin"]')).toHaveClass(/active/);
    await expect(page.locator('#liveModeHint')).toBeVisible();
    await expect(page.locator('#liveModeHint')).toHaveAttribute('data-mode', 'pin');
  });
});

test.describe('live-mode agent — pin mode hover + click', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('hover paints outline overlay in pin mode', async ({ page }) => {
    await waitForAgentReady(page);
    await enterPinMode(page);
    // Move pointer onto a stable element; the agent must show #hunkyard-agent-overlay.
    const target = getIframe(page).locator('#primary-btn');
    await target.scrollIntoViewIfNeeded();
    await target.hover();
    const overlay = getIframe(page).locator('#hunkyard-agent-overlay');
    await expect(overlay).toBeAttached();
    await expect.poll(
      () => overlay.evaluate((el) => (el as HTMLElement).style.display !== 'none'),
    ).toBe(true);
  });

  test('click in pin mode posts selection with dom_anchor', async ({ page }) => {
    await waitForAgentReady(page);
    // Reset chrome message log so we can find the freshly-posted selection.
    await page.evaluate(() => {
      (window as unknown as { __hunkyardLiveMessages?: unknown[] }).__hunkyardLiveMessages = [];
    });
    await enterPinMode(page);
    await getIframe(page).locator('#primary-btn').click();
    // The chrome logs every inbound postMessage from the agent.
    await expect.poll(
      () => page.evaluate(() => {
        const log = (window as unknown as { __hunkyardLiveMessages?: { type: string; dom_anchor?: { pathname?: string } }[] })
          .__hunkyardLiveMessages || [];
        return log.find((m) => m.type === 'selection') || null;
      }),
      { timeout: 10_000 },
    ).not.toBeNull();
    const sel = await page.evaluate(() => {
      const log = (window as unknown as { __hunkyardLiveMessages?: { type: string; dom_anchor?: { pathname?: string; css_selector?: string; tag_chain?: string[] } }[] })
        .__hunkyardLiveMessages || [];
      return log.find((m) => m.type === 'selection') || null;
    });
    expect(sel?.dom_anchor?.pathname).toBe('/');
    expect(typeof sel?.dom_anchor?.css_selector).toBe('string');
    expect(Array.isArray(sel?.dom_anchor?.tag_chain)).toBe(true);
  });
});

test.describe('live-mode agent — pin-mode interaction suppression', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('pointerdown on a draggable element is preventDefault-ed in pin mode', async ({ page }) => {
    await waitForAgentReady(page);
    // Reset the message log BEFORE navigating so the agent-ready check below
    // observes the new iframe's handshake, not a stale one from /.
    await page.evaluate(() => {
      (window as unknown as { __hunkyardLiveMessages?: unknown[] }).__hunkyardLiveMessages = [];
    });
    await setIframeRoute(page, '/widgets');
    await expect(getIframe(page).locator('#widgets-title')).toBeVisible();
    // Re-handshake against the new document's agent.
    await expect.poll(
      () => page.evaluate(() => {
        const log = (window as unknown as { __hunkyardLiveMessages?: { type: string }[] })
          .__hunkyardLiveMessages;
        return Array.isArray(log) && log.some((e) => e.type === 'agent-ready');
      }),
      { timeout: 15_000 },
    ).toBe(true);
    await enterPinMode(page);
    // Wait for the agent inside /widgets to actually flip to pin mode (the
    // chrome's set-mode postMessage is async).
    await expect.poll(
      () => getIframe(page).locator('body').evaluate(() => {
        return (window as unknown as { __hunkyardAgentState?: { mode?: string } })
          .__hunkyardAgentState?.mode;
      }),
    ).toBe('pin');
    // A cancelable mousedown exercises drag suppression without browser drag heuristics.
    const defaultPrevented = await getIframe(page).locator('body').evaluate(() => {
      const target = document.getElementById('widgets-draggable');
      if (!target) return false;
      const ev = new MouseEvent('mousedown', { bubbles: true, cancelable: true, button: 0 });
      target.dispatchEvent(ev);
      return ev.defaultPrevented;
    });
    expect(defaultPrevented).toBe(true);
  });

  test('Enter and Space select a focused button without activating it', async ({ page }) => {
    await waitForAgentReady(page);
    // Clear chrome message log so the agent-ready poll below observes the
    // /widgets agent's handshake, not a stale one from /.
    await page.evaluate(() => {
      (window as unknown as { __hunkyardLiveMessages?: unknown[] }).__hunkyardLiveMessages = [];
    });
    await setIframeRoute(page, '/widgets');
    await expect(getIframe(page).locator('#widgets-title')).toBeVisible();
    await expect.poll(
      () => page.evaluate(() => {
        const log = (window as unknown as { __hunkyardLiveMessages?: { type: string }[] })
          .__hunkyardLiveMessages;
        return Array.isArray(log) && log.some((e) => e.type === 'agent-ready');
      }),
      { timeout: 15_000 },
    ).toBe(true);
    await enterPinMode(page);
    // Wait for the agent (not just the chrome's button class) to flip to pin
    // mode — set-mode postMessage is async and keyboard selection
    // gates on the agent's own state.mode.
    await expect.poll(
      () => getIframe(page).locator('body').evaluate(() => {
        return (window as unknown as { __hunkyardAgentState?: { mode?: string } })
          .__hunkyardAgentState?.mode;
      }),
    ).toBe('pin');
    await getIframe(page).locator('body').evaluate(() => {
      (window as unknown as { __widgetsBtnActivations?: number }).__widgetsBtnActivations = 0;
    });
    const btn = getIframe(page).locator('#widgets-btn');
    const draft = page.locator('.hunkyard-live-composer-body');
    for (const key of ['Enter', 'Space']) {
      await btn.focus();
      await btn.press(key);
      await expect(draft).toBeFocused();
      await expect(page.locator('.hunkyard-live-composer-target')).toHaveText('Activate');
      if (key === 'Space') {
        const parentTarget = page.getByRole('button', { name: 'Select parent' });
        await parentTarget.press('Enter');
        await expect(getIframe(page).locator('main')).toHaveClass(/hunkyard-live-pending-highlight/);
        await parentTarget.press('Enter');
        await expect(getIframe(page).locator('body')).toHaveClass(/hunkyard-live-pending-highlight/);
        await expect(parentTarget).toBeHidden();
      }
      await draft.press('Escape');
      await expect(btn).toBeFocused();
    }
    const activations = await getIframe(page).locator('body').evaluate(() => {
      return (window as unknown as { __widgetsBtnActivations?: number }).__widgetsBtnActivations ?? -1;
    });
    expect(activations).toBe(0);
    await exitPinMode(page);
    await expect.poll(() => btn.evaluate(() => {
      return (window as unknown as { __hunkyardAgentState?: { mode?: string } })
        .__hunkyardAgentState?.mode;
    })).toBe('navigate');
    await btn.press('Enter');
    await expect.poll(() => btn.evaluate(() => {
      return (window as unknown as { __widgetsBtnActivations?: number }).__widgetsBtnActivations;
    })).toBe(1);
  });

  test('typing into an <input> still works in pin mode (suppression carve-out)', async ({ page }) => {
    await waitForAgentReady(page);
    await page.evaluate(() => {
      (window as unknown as { __hunkyardLiveMessages?: unknown[] }).__hunkyardLiveMessages = [];
    });
    await setIframeRoute(page, '/widgets');
    await expect(getIframe(page).locator('#widgets-title')).toBeVisible();
    await expect.poll(
      () => page.evaluate(() => {
        const log = (window as unknown as { __hunkyardLiveMessages?: { type: string }[] })
          .__hunkyardLiveMessages;
        return Array.isArray(log) && log.some((e) => e.type === 'agent-ready');
      }),
      { timeout: 15_000 },
    ).toBe(true);
    await enterPinMode(page);
    await expect.poll(
      () => getIframe(page).locator('body').evaluate(() => {
        return (window as unknown as { __hunkyardAgentState?: { mode?: string } })
          .__hunkyardAgentState?.mode;
      }),
    ).toBe('pin');
    const input = getIframe(page).locator('#widgets-input');
    await input.focus();
    await page.keyboard.type('hello', { delay: 10 });
    await expect(input).toHaveValue('hello');
  });
});

test.describe('live-mode agent — selection round-trip', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('selection event opens the composer with anchor chip', async ({ page }) => {
    await openPinComposer(page);
    await expect(page.locator('.hunkyard-live-composer')).toBeVisible();
    // Composer's chip carries the accessible name or a derived label, not raw outerHTML.
    const chip = page.locator('.hunkyard-live-composer-target');
    await expect(chip).toBeVisible();
    await expect(chip).toContainText(/Primary/);
  });

  test('save composer POSTs /api/file/comments with dom_anchor and prepends row', async ({ page }) => {
    await openPinComposer(page);
    const postPromise = page.waitForResponse((r) =>
      r.url().includes('/api/file/comments') && r.request().method() === 'POST',
    );
    await page.locator('.hunkyard-live-composer-body').fill('Pin saved via agent test');
    await page.locator('.hunkyard-live-composer-save').click();
    const resp = await postPromise;
    expect(resp.ok()).toBeTruthy();
    // Body must include the dom_anchor that the agent built.
    const sent = resp.request().postDataJSON() as { dom_anchor?: { pathname?: string }; body?: string };
    expect(sent.dom_anchor?.pathname).toBe('/');
    expect(sent.body).toBe('Pin saved via agent test');
    // Composer closes; row appears in the panel.
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
    await expect(page.locator('#commentsPanelBody .hunkyard-live-comment-row')).toHaveCount(1);
  });

  test('save error shows inline error and does not close composer', async ({ page }) => {
    await openPinComposer(page);
    await page.route('**/api/file/comments?path=*', (route) => (
      route.request().method() === 'POST'
        ? route.fulfill({ status: 500, contentType: 'text/plain', body: 'disk full' })
        : route.continue()
    ));
    await page.locator('.hunkyard-live-composer-body').fill('Pin that fails to save');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer-error')).toHaveText('Could not save the comment. Your draft is kept.');
    await expect(page.locator('.hunkyard-live-composer')).toBeVisible();
    await expect(page.locator('.hunkyard-live-composer-body')).toHaveValue('Pin that fails to save');
  });

  test('cancel composer keeps agent in Pin mode for rapid pinning', async ({ page }) => {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-cancel').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
    // Agent still in pin mode (so the next click pins again without re-toggling).
    await expect.poll(
      () => getIframe(page).locator('body').evaluate(() => {
        return (window as unknown as { __hunkyardAgentState?: { mode?: string } })
          .__hunkyardAgentState?.mode;
      }),
    ).toBe('pin');
  });
});

test.describe('live-mode agent — right-click ancestor menu', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('right-click in pin mode posts request-ancestor-menu with options', async ({ page }) => {
    await waitForAgentReady(page);
    await page.evaluate(() => {
      (window as unknown as { __hunkyardLiveMessages?: unknown[] }).__hunkyardLiveMessages = [];
    });
    await enterPinMode(page);
    await getIframe(page).locator('#primary-btn').click({ button: 'right' });
    const menu = page.locator('.hunkyard-live-ancestor-menu-host');
    await expect(menu.getByText('button#primary-btn', { exact: true })).toBeVisible();
    await expect(menu.getByText('main#main', { exact: true })).toBeVisible();
  });
});

test.describe('live-mode agent — focus-state protocol', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('agent posts focus-state {in_input:true} on focusin into INPUT and false on focusout', async ({ page }) => {
    await waitForAgentReady(page);
    await setIframeRoute(page, '/widgets');
    await expect(getIframe(page).locator('#widgets-title')).toBeVisible();
    await expect.poll(
      () => page.evaluate(() => {
        const log = (window as unknown as { __hunkyardLiveMessages?: { type: string }[] })
          .__hunkyardLiveMessages;
        return Array.isArray(log) && log.some((e) => e.type === 'agent-ready');
      }),
      { timeout: 15_000 },
    ).toBe(true);
    // Reset log to make the in/out sequence easy to find.
    await page.evaluate(() => {
      (window as unknown as { __hunkyardLiveMessages?: unknown[] }).__hunkyardLiveMessages = [];
    });
    const input = getIframe(page).locator('#widgets-input');
    await input.focus();
    await expect.poll(
      () => page.evaluate(() => {
        const log = (window as unknown as { __hunkyardLiveMessages?: { type: string; in_input?: boolean }[] })
          .__hunkyardLiveMessages || [];
        return log.find((m) => m.type === 'focus-state' && m.in_input === true) || null;
      }),
    ).not.toBeNull();
    await input.blur();
    await expect.poll(
      () => page.evaluate(() => {
        const log = (window as unknown as { __hunkyardLiveMessages?: { type: string; in_input?: boolean }[] })
          .__hunkyardLiveMessages || [];
        return log.find((m) => m.type === 'focus-state' && m.in_input === false) || null;
      }),
    ).not.toBeNull();
  });
});

test.describe('live-mode agent — shadow DOM host fallback', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('clicking inside shadow DOM labels and saves the shadow host', async ({ page, request }) => {
    await waitForAgentReady(page);
    await page.evaluate(() => {
      (window as unknown as { __hunkyardLiveMessages?: unknown[] }).__hunkyardLiveMessages = [];
    });
    await setIframeRoute(page, '/widgets');
    await expect(getIframe(page).locator('#widgets-title')).toBeVisible();
    await expect.poll(
      () => page.evaluate(() => {
        const log = (window as unknown as { __hunkyardLiveMessages?: { type: string }[] })
          .__hunkyardLiveMessages;
        return Array.isArray(log) && log.some((e) => e.type === 'agent-ready');
      }),
      { timeout: 15_000 },
    ).toBe(true);
    await enterPinMode(page);
    await expect.poll(
      () => getIframe(page).locator('body').evaluate(() => {
        return (window as unknown as { __hunkyardAgentState?: { mode?: string } })
          .__hunkyardAgentState?.mode;
      }),
    ).toBe('pin');
    await page.evaluate(() => {
      (window as unknown as { __hunkyardLiveMessages?: unknown[] }).__hunkyardLiveMessages = [];
    });
    // Dispatch a click that originates from the inner shadow button. The
    // event's composedPath() includes the shadow target, which the agent uses
    // to detect shadow-DOM membership (elementFromPoint retargets to the host).
    await getIframe(page).locator('body').evaluate(() => {
      const host = document.getElementById('shadow-host') as HTMLElement | null;
      host?.setAttribute('aria-label', 'Widget shell');
      const sr = host?.shadowRoot;
      const btn = sr?.getElementById('shadow-btn') as HTMLElement | null;
      if (!btn) throw new Error('shadow-btn not found');
      const rect = btn.getBoundingClientRect();
      btn.dispatchEvent(new MouseEvent('click', {
        bubbles: true, cancelable: true, composed: true, button: 0,
        clientX: rect.left + rect.width / 2,
        clientY: rect.top + rect.height / 2,
      }));
    });
    await expect(page.locator('.hunkyard-live-composer-target')).toHaveText('Shadow host · in shadow');
    await expect(getIframe(page).locator('#shadow-host')).toHaveClass(/hunkyard-live-pending-highlight/);
    const draft = page.getByRole('textbox', { name: 'Live comment' });
    await draft.fill('The shadow control needs space.');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(draft).toHaveCount(0);
    const saved = await request.get('/api/file/comments?path=%2Fwidgets');
    await expect(saved).toBeOK();
    expect(await saved.json()).toEqual([expect.objectContaining({
      dom_anchor: expect.objectContaining({
        css_selector: '#shadow-host',
        accessible_name: 'Widget shell',
        shadow_target_label: 'in shadow',
      }),
    })]);
  });
});

test.describe('live-mode agent — end-to-end pin flow', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('end-to-end: pin → composer → save → row appears in panel', async ({ page }) => {
    await openPinComposer(page);
    await page.locator('.hunkyard-live-composer-body').fill('End-to-end pin');
    await page.locator('.hunkyard-live-composer-save').click();
    await expect(page.locator('.hunkyard-live-composer')).toHaveCount(0);
    await expect(page.locator('#commentsPanelBody .hunkyard-live-comment-row')).toHaveCount(1);
    // And the marker was rendered inside the iframe.
    await expect(getIframe(page).locator('.hunkyard-live-marker')).toHaveCount(1);
  });
});

test.describe('re-anchoring an unplaced pin', () => {
  test.beforeEach(async ({ request }) => {
    await clearAllLivePins(request);
  });

  test('moves a pin while keeping the thread and replies', async ({ page, request }) => {
    const pin = await seedLivePin(request, 'Save control moved', {
      pathname: '/', css_selector: '#removed', tag_chain: ['BUTTON'],
    });
    const reply = await request.post(`/api/comment/${pin.id}/replies?path=%2F`, {
      data: { body: 'Keep this reply.' },
    });
    await expect(reply).toBeOK();
    await waitForAgentReady(page);
    await exitPinMode(page);
    const frame = getIframe(page);
    const card = page.locator(`.hunkyard-live-comment-row[data-id="${pin.id}"]`);
    const reanchor = card.getByRole('button', { name: 'Re-anchor', exact: true });
    await expect(card.getByText('Outdated', { exact: true })).toBeVisible();
    const first = await publishFixtureReview(request);
    await expect(first).toBeOK();
    const original = (await first.json()).batch.comments.find((comment: { id: string }) => comment.id === pin.id);
    expect(original?.pin?.selector).toBe('#removed');
    await expect(reanchor).toBeVisible();
    await reanchor.click();
    await expect(page.getByText('Select a new target for this pin.')).toBeVisible();
    await expect(frame.locator('html')).toHaveClass(/hunkyard-live-reanchor-active/);
    await frame.locator('#secondary-btn').press('Enter');
    await expect(reanchor).toHaveCount(0);
    await expect(card).toContainText('Keep this reply.');
    await expect(frame.locator(`.hunkyard-live-marker[data-pin-id="${pin.id}"]`)).toBeVisible();
    const stored = await request.get('/api/file/comments?path=%2F');
    await expect(stored).toBeOK();
    expect(await stored.json()).toEqual([expect.objectContaining({
      id: pin.id, body: 'Save control moved',
      dom_anchor: expect.objectContaining({ css_selector: '#secondary-btn' }),
      replies: [expect.objectContaining({ body: 'Keep this reply.' })],
    })]);
    const second = await publishFixtureReview(request);
    await expect(second).toBeOK();
    expect((await second.json()).batch.comments).toEqual(expect.arrayContaining([expect.objectContaining({
      id: pin.id, body: 'Save control moved', revision: original.revision,
      pin: expect.objectContaining({ selector: '#secondary-btn' }),
    })]));
  });

  test('Cancel and Escape from the app restore the original pin', async ({ page, request }) => {
    const pin = await seedLivePin(request, 'Keep the original target', {
      pathname: '/', css_selector: '#removed', tag_chain: ['BUTTON'],
    });
    await waitForAgentReady(page);
    await exitPinMode(page);
    const frame = getIframe(page);
    const reanchor = page.getByRole('button', { name: 'Re-anchor', exact: true });
    for (const cancel of ['button', 'keyboard']) {
      await reanchor.click();
      await expect(frame.locator('html')).toHaveClass(/hunkyard-live-reanchor-active/);
      await expect(page.locator('#liveModeHint')).toBeHidden();
      if (cancel === 'button') await page.getByRole('button', { name: 'Cancel re-anchor' }).click();
      else await frame.locator('#dash-link').press('Escape');
      await expect(frame.locator('html')).not.toHaveClass(/hunkyard-live-reanchor-active/);
      await expect(page.locator('#liveModeHint')).toBeVisible();
      await expect(reanchor).toBeFocused();
    }
    const stored = await request.get('/api/file/comments?path=%2F');
    await expect(stored).toBeOK();
    expect(await stored.json()).toEqual([expect.objectContaining({
      id: pin.id, dom_anchor: expect.objectContaining({ css_selector: '#removed' }),
    })]);
    await frame.locator('#dash-link').click();
    await expect(frame.locator('#dash-title')).toBeVisible();
  });

  test('opens the saved page and lets the reviewer retry a failed move', async ({ page, request }) => {
    const path = '/dashboard';
    const pin = await seedLivePin(request, 'Move a dashboard pin', {
      pathname: path, css_selector: '#removed', tag_chain: ['H1'],
    });
    await expect(await request.put(`/api/comment/${pin.id}?path=%2Fdashboard`, {
      data: { pin_status: 'outdated' },
    })).toBeOK();
    await waitForAgentReady(page);
    const reanchor = page.getByRole('button', { name: 'Re-anchor', exact: true });
    await reanchor.click();
    const frame = getIframe(page);
    const target = frame.locator('#dash-title');
    await expect(target).toBeVisible();
    await expect(frame.locator('html')).toHaveClass(/hunkyard-live-reanchor-active/);
    const pinURL = '**/api/comment/' + pin.id + '?path=%2Fdashboard';
    await page.route(pinURL, route =>
      route.request().postDataJSON()?.dom_anchor ? route.abort('failed') : route.continue());
    await target.click();
    await expect(page.getByText('Could not move the pin. Select Re-anchor to retry.')).toBeVisible();
    await expect(reanchor).toBeEnabled();
    const before = await request.get('/api/file/comments?path=%2Fdashboard');
    expect(await before.json()).toEqual([expect.objectContaining({
      id: pin.id, dom_anchor: expect.objectContaining({ css_selector: '#removed' }),
    })]);

    await page.unroute(pinURL);
    await reanchor.click();
    await expect(frame.locator('html')).toHaveClass(/hunkyard-live-reanchor-active/);
    await target.click();
    await expect(reanchor).toHaveCount(0);
    const after = await request.get('/api/file/comments?path=%2Fdashboard');
    expect(await after.json()).toEqual([expect.objectContaining({
      id: pin.id, dom_anchor: expect.objectContaining({ css_selector: '#dash-title' }),
    })]);
  });
});
