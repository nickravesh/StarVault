// A shared, slowly ticking "now", so relative times ("5 min ago") stay
// true without each row running its own timer.
export const clock = $state({ now: Date.now() });

setInterval(() => {
  clock.now = Date.now();
}, 30_000);
