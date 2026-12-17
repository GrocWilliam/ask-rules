/**
 * Suivi SSE des jobs d'indexation (import, recalcul d'un jeu, recalcul de tous les jeux).
 *
 * Événements (champ `type` de chaque ligne `data:`) :
 *   job_started {job_id}                 premier événement du POST (pas rejoué à la reprise)
 *   start       {game, files} | {total}  import/recalcul d'un jeu | recalcul de tous les jeux
 *   game_start  {index, total, game}     recalcul de tous les jeux
 *   step        {message, file?}         nouvelle étape (téléchargement, extraction, découpage…)
 *   progress    {current, total, file}   embeddings du fichier en cours
 *   warning     {message, file?}         erreur non bloquante (fichier ou section ignoré)
 *   game_done   {game, sections}         recalcul de tous les jeux
 *   game_error  {game, error}            recalcul de tous les jeux
 *   complete    {game, files, sections, duration} | {success, total, duration}   fin, succès
 *   error       {error}                  fin, échec
 *   ping        {}                       heartbeat, non transmis à onEvent
 */
export type JobEvent = { type: string; [key: string]: any };

export const JOB_STORAGE_KEY = 'ask_rules_current_job';
const TERMINAL = new Set(['complete', 'error']);

/** Lit un flux SSE jusqu'à l'événement final ; retourne false si le flux se coupe avant. */
async function readStream(res: Response, onEvent: (evt: JobEvent) => void): Promise<boolean> {
  if (res.status === 401) throw new Error('Session admin expirée : reconnectez-vous.');
  if (res.status === 404) throw new Error('Job introuvable (terminé depuis plus de 24 h ?)');
  if (!res.ok || !res.body) throw new Error(`Erreur serveur (${res.status})`);

  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffer = '';
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) return false;
      buffer += decoder.decode(value, { stream: true });
      const lines = buffer.split('\n');
      buffer = lines.pop() ?? '';
      for (const line of lines) {
        if (!line.startsWith('data: ')) continue;
        let evt: JobEvent;
        try {
          evt = JSON.parse(line.slice(6));
        } catch {
          continue;
        }
        if (evt.type === 'ping') continue;
        onEvent(evt);
        // Ne pas attendre la fermeture : un proxy peut garder la connexion ouverte
        if (TERMINAL.has(evt.type)) {
          await reader.cancel().catch(() => {});
          return true;
        }
      }
    }
  } catch {
    return false; // coupure réseau
  }
}

/**
 * Suit un job jusqu'à complete/error. `start` est la réponse du POST qui lance le job,
 * ou un id de job à reprendre. Si le flux se coupe, reprend via /api/admin/jobs/{id}/stream :
 * l'historique est rejoué, onResume permet de remettre l'affichage à zéro avant.
 */
export async function followJob(
  start: Response | string,
  onEvent: (evt: JobEvent) => void,
  { onResume, signal }: { onResume?: () => void; signal?: AbortSignal } = {}
): Promise<void> {
  let jobId = typeof start === 'string' ? start : '';
  const handle = (evt: JobEvent) => {
    if (evt.type === 'job_started') {
      jobId = evt.job_id;
      localStorage.setItem(JOB_STORAGE_KEY, jobId);
    }
    onEvent(evt);
  };
  const resume = () => fetch(`/api/admin/jobs/${jobId}/stream`, { signal });

  let finished = await readStream(typeof start === 'string' ? await resume() : start, handle);
  for (let tries = 0; !finished && jobId && tries < 5 && !signal?.aborted; tries++) {
    await new Promise((r) => setTimeout(r, 2000));
    onResume?.();
    finished = await resume()
      .then((res) => readStream(res, handle))
      .catch(() => false);
  }
  if (signal?.aborted) return;
  // Non terminé : l'id reste enregistré, JobTracker le reprendra au prochain chargement
  if (!finished) throw new Error('Suivi du job interrompu : rechargez la page pour le reprendre');
  localStorage.removeItem(JOB_STORAGE_KEY);
}
