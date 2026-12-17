"""PPO trainer (T9) — standard PPO with terminal-only reward.

Pipeline (per synchronous outer iteration, design row 62):
  1. Rollout: the farm hands the trainer a batch of observations per decision
     point (batch=64, N=1000 ticks, K=5 -> 200 decision points per episode).
     The trainer samples actions (stochastic policy) and records per-decision
     (cmd, cell_idx, logprob, value, reward, resources). Observation planes
     are stored in RAM for the update epochs.
  2. GAE: backward recursion over decision points; reward is terminal-only
     (final score at episode end, row 70) — zero for every intermediate step.
     Advantages are normalized over the flattened batch.
  3. Update: `epochs` passes over the flattened (batch*T) decision points in
     shuffled minibatches; clipped surrogate loss on the joint action
     (cmd, cell) with value loss and entropy bonus. Standard PPO.

Everything is fp32 and device-agnostic (torch.device configurable; CPU on this
box, CUDA on the Blackwell box). The terminal reward comes from the
episode_end control message; the trainer never computes rewards itself.

Action masking (T10) is owned by ml.masking: the trainer only applies the
masks it is handed (Legality instances). Masks are deterministic functions of
the stored planes + resource scalar, so the mask at update time is identical
to the one at rollout time.
"""

from __future__ import annotations

import torch
import torch.nn.functional as F
from dataclasses import dataclass

import ml.schema as schema
from ml.model import CNNConfig, MediumCNN
from ml.masking import Legality


@dataclass(frozen=True)
class PPOConfig:
    lr: float = 3e-4
    gamma: float = 0.99          # discount factor
    gae_lambda: float = 0.95     # GAE lambda
    clip_eps: float = 0.2        # PPO surrogate clip
    value_coef: float = 0.5
    entropy_coef: float = 0.01   # bonus on the joint policy (cmd + cell)
    epochs: int = 4              # update epochs per batch
    minibatch_size: int = 256    # decision points per minibatch
    max_grad_norm: float = 0.5
    seed: int = 0
    device: str = "cpu"


@dataclass
class ObservationBatch:
    """One decision point's observations for a whole batch of envs."""

    planes: torch.Tensor  # (B, C_SPATIAL, H, W) float32
    scalars: torch.Tensor  # (B, N_SCALARS) float32
    schema_version: int = schema.OBS_SCHEMA_VERSION

    def __post_init__(self) -> None:
        if self.planes.dim() != 4:
            raise ValueError("planes must be (B, C, H, W)")
        if self.scalars.dim() != 2:
            raise ValueError("scalars must be (B, N)")
        if self.planes.size(0) != self.scalars.size(0):
            raise ValueError("planes and scalars must have the same batch dim")
        if self.schema_version != schema.OBS_SCHEMA_VERSION:
            raise ValueError(
                f"observation schema version {self.schema_version} != "
                f"expected {schema.OBS_SCHEMA_VERSION} — hard error (protocol section 6)"
            )


@dataclass
class RolloutBatch:
    """Collected per decision point over a full episode (T decision points)."""

    T: int
    B: int
    planes: list[torch.Tensor]          # T of (B, C, H, W)
    scalars: list[torch.Tensor]         # T of (B, N)
    cmds: list[torch.Tensor]            # T of (B,) long — sampled cmd
    cells: list[torch.Tensor]           # T of (B,) long — flat cell idx, -1 for skip
    log_probs: list[torch.Tensor]       # T of (B,) float32 — stored log π(a)
    values: list[torch.Tensor]          # T of (B,) float32 — V(s)
    rewards: list[torch.Tensor]         # T of (B,) float32 — 0 except final step
    resources: list[torch.Tensor]       # T of (B,) float32 — actual resources at rollout
    episode_id: str = ""
    seed: int = 0
    params_hash: str = ""
    outcome: str = ""
    final_score: float = 0.0

    @property
    def N(self) -> int:
        return self.T * self.B


class PPOTrainer:
    """Single-process PPO trainer. Device-agnostic, fp32."""

    def __init__(self, model: MediumCNN | None = None, config: PPOConfig | None = None):
        self.config = config or PPOConfig()
        self.device = torch.device(self.config.device)
        self.model = model or MediumCNN()
        self.model.to(self.device)
        self.optimizer = torch.optim.Adam(self.model.parameters(), lr=self.config.lr)
        torch.manual_seed(self.config.seed)

    # ------------------------------------------------------------------ rollout

    @torch.no_grad()
    def sample_actions(
        self,
        planes: torch.Tensor,
        scalars: torch.Tensor,
        legality: Legality | None = None,
    ) -> tuple[torch.Tensor, torch.Tensor, torch.Tensor, torch.Tensor]:
        """Sample one joint action per env from the current policy.

        Args:
            planes: (B, C, H, W) — 5 spatial channels
            scalars: (B, N) — 5 scalars
            legality: T10 Legality provider (masks); None = unmasked fallback

        Returns:
            cmds (B,) long, cells (B,) long (flat idx, -1 for skip),
            log_probs (B,) float32, values (B,) float32
        """
        planes = planes.to(self.device)
        scalars = scalars.to(self.device)

        plane_logits, cmd_logits, value = self.model(planes, scalars)

        # ---- command stage ----
        if legality is not None:
            cmd_mask = legality.cmd_mask(planes)
            cmd_logits = cmd_logits.masked_fill(~cmd_mask, float("-inf"))
            if not bool((cmd_mask.sum(dim=1) >= 1).all()):
                raise ValueError("no legal command left after masking")
        cmd_dist = F.softmax(cmd_logits, dim=-1)
        cmd_dist = cmd_dist / cmd_dist.sum(dim=-1, keepdim=True).clamp_min(1e-12)

        cmds = torch.multinomial(cmd_dist, 1).squeeze(1)

        # ---- cell stage (skip -> nil target; otherwise masked softmax over cells) ----
        B, H, W = planes.size(0), planes.size(2), planes.size(3)
        cells = torch.full((B,), -1, dtype=torch.long, device=self.device)
        log_probs = torch.zeros(B, device=self.device)

        for b in range(B):
            cmd = int(cmds[b].item())
            lp_cmd = torch.log(cmd_dist[b, cmd].clamp_min(1e-12))
            if cmd == schema.ACTION_SKIP:
                log_probs[b] = lp_cmd
                continue
            logits_row = plane_logits[b].flatten()
            if legality is not None:
                mask_row = legality.cell_mask(planes[b:b + 1], cmd).reshape(-1)
                logits_row = logits_row.masked_fill(~mask_row, float("-inf"))
            cell_dist = F.softmax(logits_row, dim=-1)
            s = cell_dist.sum()
            if not torch.isfinite(s) or s <= 0:
                raise ValueError(f"no legal cell left after masking (cmd={cmd})")
            cell_dist = cell_dist / s
            cell_idx = torch.multinomial(cell_dist, 1).item()
            cells[b] = cell_idx
            log_probs[b] = lp_cmd + torch.log(cell_dist[cell_idx].clamp_min(1e-12))

        return cmds, cells, log_probs, value.squeeze(-1)

    def build_rollout(
        self,
        obs_steps: list[ObservationBatch],
        legality_steps: list[Legality] | None = None,
        rewards: list[torch.Tensor] | None = None,
        terminal_reward_step: int | None = None,
        terminal_rewards: torch.Tensor | None = None,
        episode_id: str = "",
        seed: int = 0,
        params_hash: str = "",
        outcome: str = "",
        final_score: float = 0.0,
    ) -> RolloutBatch:
        """Run the policy over a full episode. Records everything for the update.

        Args:
            obs_steps: T entries, one ObservationBatch per decision point
            legality_steps: T of Legality (one per decision point); if None, the
                trainer samples unmasked (documented fallback — use T10 masks!)
            rewards: T of (B,) tensors — defaults to 0 except terminal step
            terminal_reward_step: index holding the terminal reward
            terminal_rewards: (B,) final-score tensor at the terminal step
        """
        T = len(obs_steps)
        B = obs_steps[0].planes.size(0)
        rollout = RolloutBatch(
            T=T, B=B, planes=[], scalars=[], cmds=[], cells=[], log_probs=[],
            values=[], rewards=[], resources=[],
            episode_id=episode_id, seed=seed, params_hash=params_hash,
            outcome=outcome, final_score=final_score,
        )

        for t in range(T):
            obs = obs_steps[t]
            planes, scalars = obs.planes, obs.scalars
            legality = legality_steps[t] if legality_steps is not None else None

            cmds, cells, log_probs, values = self.sample_actions(planes, scalars, legality=legality)

            rollout.planes.append(planes.cpu())
            rollout.scalars.append(scalars.cpu())
            rollout.cmds.append(cmds.cpu())
            rollout.cells.append(cells.cpu())
            rollout.log_probs.append(log_probs.cpu())
            rollout.values.append(values.cpu())
            if rewards is not None and rewards[t] is not None:
                rollout.rewards.append(rewards[t].cpu())
            else:
                rollout.rewards.append(torch.zeros(B))
            if legality is not None and legality.resources is not None:
                rollout.resources.append(legality.resources.cpu())
            else:
                rollout.resources.append(torch.zeros(B))

        if terminal_rewards is not None:
            step = terminal_reward_step if terminal_reward_step is not None else T - 1
            rollout.rewards[step] = terminal_rewards.cpu()

        return rollout

    # ------------------------------------------------------------------ GAE

    @staticmethod
    def compute_gae(
        values: list[torch.Tensor],
        rewards: list[torch.Tensor],
        gamma: float,
        gae_lambda: float,
        done: list[torch.Tensor] | None = None,
    ) -> tuple[list[torch.Tensor], list[torch.Tensor]]:
        """Backward GAE recursion over decision points (per env).

        Returns (advantages, returns), each a list of T (B,) tensors.
        """
        T = len(values)
        device = values[0].device
        if done is None:
            done = [torch.zeros(values[t].size(0), dtype=torch.bool, device=device) for t in range(T)]

        advantages: list[torch.Tensor] = [None] * T  # type: ignore[list-item]
        next_adv = torch.zeros(values[0].size(0), device=device)
        for t in range(T - 1, -1, -1):
            vt = values[t]
            rt = rewards[t]
            done_t = done[t]
            if t == T - 1:
                next_value = torch.zeros_like(vt)
            else:
                next_value = values[t + 1]
            next_value = next_value * (~done_t).float()
            delta = rt + gamma * next_value - vt
            adv = delta + gamma * gae_lambda * next_adv
            advantages[t] = adv
            next_adv = adv

        returns = [a + v for a, v in zip(advantages, values)]
        return advantages, returns

    # ------------------------------------------------------------------ update

    def update(self, rollout: RolloutBatch) -> dict:
        """PPO update over a full rollout. Masks are re-derived deterministically
        from the stored planes + the stored resource scalar (identical to rollout).

        Returns diagnostics (means over minibatches).
        """
        cfg = self.config
        T, B = rollout.T, rollout.B
        device = self.device

        planes_t = torch.cat([p.to(device) for p in rollout.planes], dim=0)   # (T*B, C, H, W)
        scalars_t = torch.cat([s.to(device) for s in rollout.scalars], dim=0)  # (T*B, N)
        cmds_t = torch.cat([c.to(device) for c in rollout.cmds], dim=0)
        cells_t = torch.cat([c.to(device) for c in rollout.cells], dim=0)
        old_logp_t = torch.cat([lp.to(device) for lp in rollout.log_probs], dim=0)
        values_t = torch.cat([v.to(device) for v in rollout.values], dim=0)
        rewards_t = torch.cat([r.to(device) for r in rollout.rewards], dim=0)
        resources_t = torch.cat([r.to(device) for r in rollout.resources], dim=0)

        values_tb = values_t.reshape(T, B)
        rewards_tb = rewards_t.reshape(T, B)
        done_tb = torch.zeros(T, B, dtype=torch.bool, device=device)
        done_tb[T - 1] = True

        advantages_list, returns_list = self.compute_gae(
            [values_tb[t] for t in range(T)],
            [rewards_tb[t] for t in range(T)],
            cfg.gamma, cfg.gae_lambda,
            done=[done_tb[t] for t in range(T)],
        )
        advantages_tb = torch.stack(advantages_list, dim=0)
        returns_tb = torch.stack(returns_list, dim=0)

        adv_flat = advantages_tb.reshape(-1)
        adv_norm = (adv_flat - adv_flat.mean()) / (adv_flat.std() + 1e-8)
        ret_flat = returns_tb.reshape(-1)

        N = T * B
        diagnostics = {
            "loss": 0.0, "policy_loss": 0.0, "value_loss": 0.0,
            "entropy": 0.0, "approx_kl": 0.0, "clip_frac": 0.0,
            "n_minibatches": 0,
        }
        n_batches = 0

        for epoch in range(cfg.epochs):
            perm = torch.randperm(N, device=device)
            for start in range(0, N, cfg.minibatch_size):
                idx = perm[start:start + cfg.minibatch_size]

                mb_planes = planes_t[idx]
                mb_scalars = scalars_t[idx]
                mb_cmds = cmds_t[idx]
                mb_cells = cells_t[idx]
                mb_old_logp = old_logp_t[idx]
                mb_adv = adv_norm[idx]
                mb_ret = ret_flat[idx]
                mb_resources = resources_t[idx]

                # per-env legality (fresh Legality per row — same inputs as rollout)
                legality = Legality(resources=mb_resources)
                mb_cmd_mask = legality.cmd_mask(mb_planes)

                self.optimizer.zero_grad()

                plane_logits, cmd_logits, value = self.model(mb_planes, mb_scalars)

                cmd_logits = cmd_logits.masked_fill(~mb_cmd_mask, float("-inf"))
                cmd_dist = F.softmax(cmd_logits, dim=-1)
                cmd_dist = cmd_dist / cmd_dist.sum(dim=-1, keepdim=True).clamp_min(1e-12)

                log_probs = torch.zeros(idx.size(0), device=device)
                ent_total = torch.zeros(idx.size(0), device=device)
                for i in range(idx.size(0)):
                    cmd = int(mb_cmds[i].item())
                    log_cmd = torch.log(cmd_dist[i, cmd].clamp_min(1e-12))
                    cell_lp = torch.zeros((), device=device)
                    cell_ent = torch.zeros((), device=device)
                    if cmd != schema.ACTION_SKIP:
                        mask_row = legality.cell_mask(mb_planes[i:i + 1], cmd).reshape(-1)
                        logits_row = plane_logits[i].flatten()
                        logits_row = logits_row.masked_fill(~mask_row, float("-inf"))
                        cell_dist = F.softmax(logits_row, dim=-1)
                        s = cell_dist.sum()
                        if not torch.isfinite(s) or s <= 0:
                            raise ValueError("no legal cell left in update")
                        cell_dist = cell_dist / s
                        cell_lp = torch.log(cell_dist[mb_cells[i]].clamp_min(1e-12))
                        cell_ent = -(cell_dist * torch.log(cell_dist.clamp_min(1e-12))).sum()
                    log_probs[i] = log_cmd + cell_lp
                    ent_total[i] = (-(cmd_dist[i] * torch.log(cmd_dist[i].clamp_min(1e-12))).sum()) + cell_ent

                ratio = torch.exp(log_probs - mb_old_logp)
                surrogate_new = ratio * mb_adv
                surrogate_clipped = torch.clamp(ratio, 1.0 - cfg.clip_eps, 1.0 + cfg.clip_eps) * mb_adv
                policy_loss = -torch.min(surrogate_new, surrogate_clipped).mean()

                value_loss = 0.5 * (value.squeeze(-1) - mb_ret).pow(2).mean()
                entropy = ent_total.mean()

                loss = policy_loss + cfg.value_coef * value_loss - cfg.entropy_coef * entropy
                loss.backward()
                torch.nn.utils.clip_grad_norm_(self.model.parameters(), cfg.max_grad_norm)
                self.optimizer.step()

                diagnostics["loss"] += policy_loss.item() + cfg.value_coef * value_loss.item() - cfg.entropy_coef * entropy.item()
                diagnostics["policy_loss"] += policy_loss.item()
                diagnostics["value_loss"] += value_loss.item()
                diagnostics["entropy"] += entropy.item()
                diagnostics["approx_kl"] += (log_probs - mb_old_logp).abs().mean().item()
                diagnostics["clip_frac"] += ((ratio - 1.0).abs() > cfg.clip_eps).float().mean().item()
                n_batches += 1

        if n_batches:
            for k in ("loss", "policy_loss", "value_loss", "entropy", "approx_kl", "clip_frac"):
                diagnostics[k] /= n_batches
        diagnostics["n_minibatches"] = n_batches
        return diagnostics
