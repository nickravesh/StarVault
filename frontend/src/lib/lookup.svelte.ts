// ProfileLookup finds a GitHub profile as the user types, then follows the
// estimate of the space its stars need. The welcome screen and "Add a
// GitHub profile" share it. Create it while a component initialises.
import { VS, asProblem, onChange } from "./api";
import { normalizeLogin } from "./login";
import { bytes, plural } from "./format";
import type { Problem, Profile } from "$bindings/starvault/core/domain/models";
import type { Estimate } from "$bindings/starvault/core/vault/models";

/** retryEvery is how long to wait between tries while GitHub can't be reached. */
const retryEvery = 5000;

export class ProfileLookup {
  text = $state("");
  profile = $state<Profile | null>(null);
  problem = $state<Problem | null>(null);
  looking = $state(false);
  estimate = $state<Estimate | null>(null);
  login = $derived(normalizeLogin(this.text));
  offline = $derived(this.problem?.code === "net.offline");
  #seq = 0;

  constructor() {
    // Look the user up once the text is a well-formed login and typing has
    // paused for 600 ms. Offline, it's tried again until GitHub answers; what
    // was said stays on screen meanwhile.
    $effect(() => {
      const l = this.login;
      const mine = ++this.#seq;
      this.profile = null;
      this.estimate = null;
      this.problem = null;
      this.looking = !!l;
      if (!l) return;
      let timer = 0;
      const look = async () => {
        // A pasted address becomes the name it holds (story 1.1).
        if (this.text.includes("/")) this.text = l;
        try {
          const p = await VS.LookupProfile(l);
          if (mine !== this.#seq) return;
          this.problem = null;
          this.profile = p;
          this.#loadEstimate();
        } catch (e) {
          if (mine !== this.#seq) return;
          const problem = asProblem(e);
          this.problem = problem;
          if (problem.code === "net.offline") timer = window.setTimeout(look, retryEvery);
        } finally {
          if (mine === this.#seq) this.looking = false;
        }
      };
      timer = window.setTimeout(look, 600);
      return () => {
        this.#seq++; // an answer still on its way is for nobody
        clearTimeout(timer);
      };
    });
    $effect(() =>
      onChange((c) => {
        if (this.profile && c.estimate && c.estimate.toLowerCase() === this.profile.login.toLowerCase()) this.#loadEstimate();
      }),
    );
  }

  async #loadEstimate() {
    if (!this.profile) return;
    const mine = this.#seq;
    try {
      const e = await VS.Estimate(this.profile.login);
      if (mine === this.#seq) this.estimate = e;
    } catch {
      // The estimate is a courtesy; everything works without it.
    }
  }
}

/** breakdown says what an estimate's repos need, e.g. "About 9 GB: …". */
export function breakdown(e: Estimate): string {
  const b = e.breakdown;
  const parts = [plural(b.fullCount, "repo with full history", "repos with full history")];
  if (b.currentCount > 0) {
    parts.push(`${plural(b.currentCount, "large one", "large ones")} as current version only (kept if deleted, not if rewritten)`);
  }
  if (b.heldCount > 0) {
    parts.push(`${plural(b.heldCount, "very large one waits", "very large ones wait")} for your OK`);
  }
  const more = e.inVault > 0 ? " more" : "";
  const head = e.done ? `About ${bytes(b.totalBytes)}${more}` : `So far about ${bytes(b.totalBytes)}${more}`;
  return `${head}: ${parts.join(", ")}.`;
}
