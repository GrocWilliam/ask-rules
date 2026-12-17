<script lang="ts">
  /**
   * JobTracker.svelte - Reprend le suivi d'un job d'indexation après rechargement de la page.
   *
   * Usage : <JobTracker />
   *
   * Les pages qui lancent un job le suivent elles-mêmes (followJob) ; l'id du job
   * en cours reste dans localStorage tant qu'il n'est pas terminé. Au chargement,
   * ce composant reprend ce job et affiche sa progression.
   */
  import { onMount, onDestroy } from 'svelte';
  import { followJob, JOB_STORAGE_KEY, type JobEvent } from '$lib/jobStream';

  let jobId = '';
  let active = false;
  let events: Array<{ type: string; data: JobEvent; timestamp: Date }> = [];
  let status: 'running' | 'completed' | 'failed' = 'running';
  let progress: { current: number; total: number } | null = null;
  let message = '';
  let error = '';
  let controller: AbortController | null = null;

  function handleEvent(data: JobEvent) {
    events = [...events, { type: data.type, data, timestamp: new Date() }].slice(-100);
    if (data.type === 'progress') progress = { current: data.current, total: data.total };
    else if (data.type === 'step' || data.type === 'warning') message = data.message;
    else if (data.type === 'complete') status = 'completed';
    else if (data.type === 'error') {
      status = 'failed';
      error = data.error || 'Une erreur est survenue';
    }
  }

  async function resume(id: string) {
    jobId = id;
    active = true;
    controller = new AbortController();
    try {
      await followJob(id, handleEvent, {
        signal: controller.signal,
        onResume: () => (events = []),
      });
    } catch (err) {
      if (controller.signal.aborted) return;
      status = 'failed';
      error = err instanceof Error ? err.message : String(err);
      localStorage.removeItem(JOB_STORAGE_KEY);
    }
  }

  /** Arrêter le suivi (le job continue côté serveur) ou fermer le panneau. */
  function cancel() {
    controller?.abort();
    localStorage.removeItem(JOB_STORAGE_KEY);
    active = false;
  }

  onMount(() => {
    const savedJobId = localStorage.getItem(JOB_STORAGE_KEY);
    if (savedJobId) resume(savedJobId);
  });

  onDestroy(() => controller?.abort());

  $: progressPercent = progress?.total ? Math.round((progress.current / progress.total) * 100) : 0;
</script>

{#if active}
  <div
    class="job-tracker"
    class:completed={status === 'completed'}
    class:failed={status === 'failed'}
  >
    <div class="header">
      <h3>
        {#if status === 'running'}
          ⚙️ Traitement en cours
        {:else if status === 'completed'}
          ✅ Terminé
        {:else if status === 'failed'}
          ❌ Échec
        {/if}
      </h3>

      {#if status === 'running'}
        <button on:click={cancel} class="cancel-btn"> Arrêter le suivi </button>
      {/if}
    </div>

    <div class="job-info">
      <p class="job-id">Job ID: <code>{jobId}</code></p>

      {#if status === 'running' && progress}
        <div class="progress-bar">
          <div class="progress-fill" style="width: {progressPercent}%"></div>
        </div>
        <p class="progress-text">
          {progress.current} / {progress.total} ({progressPercent}%)
          {#if message}
            <span class="progress-message">{message}</span>
          {/if}
        </p>
      {/if}

      {#if error}
        <p class="error">{error}</p>
      {/if}
    </div>

    <details class="events-log">
      <summary>📋 Historique des événements ({events.length})</summary>
      <div class="events-list">
        {#each events.slice().reverse() as event, i (i)}
          <div class="event">
            <span class="event-time">{event.timestamp.toLocaleTimeString()}</span>
            <span class="event-type">{event.type}</span>
            <span class="event-data">{JSON.stringify(event.data, null, 2)}</span>
          </div>
        {/each}
      </div>
    </details>

    {#if status === 'completed' || status === 'failed'}
      <button on:click={cancel} class="close-btn"> Fermer </button>
    {/if}
  </div>
{/if}

<style>
  .job-tracker {
    position: fixed;
    bottom: 20px;
    right: 20px;
    width: 400px;
    max-width: 90vw;
    background: white;
    border: 2px solid #3b82f6;
    border-radius: 8px;
    padding: 16px;
    box-shadow: 0 4px 12px rgba(0, 0, 0, 0.15);
    z-index: 1000;
  }

  .job-tracker.completed {
    border-color: #10b981;
  }

  .job-tracker.failed {
    border-color: #ef4444;
  }

  .header {
    display: flex;
    justify-content: space-between;
    align-items: center;
    margin-bottom: 12px;
  }

  h3 {
    margin: 0;
    font-size: 16px;
    font-weight: 600;
  }

  .cancel-btn,
  .close-btn {
    padding: 4px 12px;
    font-size: 12px;
    border: 1px solid #d1d5db;
    background: white;
    border-radius: 4px;
    cursor: pointer;
  }

  .cancel-btn:hover,
  .close-btn:hover {
    background: #f3f4f6;
  }

  .job-info {
    margin-bottom: 12px;
  }

  .job-id {
    font-size: 12px;
    color: #6b7280;
    margin: 4px 0;
  }

  .job-id code {
    background: #f3f4f6;
    padding: 2px 6px;
    border-radius: 3px;
    font-size: 11px;
  }

  .progress-bar {
    width: 100%;
    height: 8px;
    background: #e5e7eb;
    border-radius: 4px;
    overflow: hidden;
    margin: 8px 0;
  }

  .progress-fill {
    height: 100%;
    background: linear-gradient(90deg, #3b82f6, #2563eb);
    transition: width 0.3s ease;
  }

  .progress-text {
    font-size: 13px;
    color: #374151;
    margin: 4px 0;
  }

  .progress-message {
    display: block;
    font-size: 12px;
    color: #6b7280;
    margin-top: 2px;
  }

  .error {
    color: #ef4444;
    font-size: 13px;
    margin: 8px 0;
    padding: 8px;
    background: #fef2f2;
    border-radius: 4px;
  }

  .events-log {
    margin-top: 12px;
    border-top: 1px solid #e5e7eb;
    padding-top: 8px;
  }

  .events-log summary {
    cursor: pointer;
    font-size: 13px;
    font-weight: 500;
    color: #374151;
    user-select: none;
  }

  .events-log summary:hover {
    color: #3b82f6;
  }

  .events-list {
    max-height: 200px;
    overflow-y: auto;
    margin-top: 8px;
    font-size: 11px;
    font-family: monospace;
  }

  .event {
    display: flex;
    flex-direction: column;
    padding: 4px;
    border-bottom: 1px solid #f3f4f6;
  }

  .event-time {
    color: #6b7280;
  }

  .event-type {
    color: #3b82f6;
    font-weight: 600;
  }

  .event-data {
    color: #374151;
    white-space: pre-wrap;
    word-break: break-all;
  }

  .close-btn {
    width: 100%;
    margin-top: 12px;
    padding: 8px;
  }
</style>
