"""T9 PPO trainer — smoke tests on tiny config (CPU, milliseconds)."""

import torch

import ml.schema as schema
from ml.model import CNNConfig, MediumCNN
from ml.masking import Legality
from ml.ppo import ObservationBatch, PPOConfig, PPOTrainer


def _obs_planes(B=2, cfg=None):
    """Sparse occupancy: 1 zombie, 1 unit, 1 wall, 1 tower, 1 city cell."""
    cfg = cfg or CNNConfig().tiny()
    planes = torch.zeros(B, schema.C_SPATIAL, cfg.grid_h, cfg.grid_w)
    planes[:, schema.Z_ZOMBIE, 0, 0] = 0.5
    planes[:, schema.Z_UNIT, cfg.grid_h // 2, cfg.grid_w // 2] = 1.0
    planes[:, schema.Z_WALL, 1, 1] = 1.0
    planes[:, schema.Z_TOWER, 2, 2] = 1.0
    planes[:, schema.Z_CITY_HP, cfg.grid_h // 2, cfg.grid_w - 1] = 0.8
    return planes


def _obs(t=3, B=2, cfg=None):
    cfg = cfg or CNNConfig().tiny()
    obs_steps = []
    for i in range(t):
        planes = _obs_planes(B, cfg)
        scalars = torch.rand(B, schema.N_SCALARS)
        obs_steps.append(ObservationBatch(planes=planes, scalars=scalars))
    return obs_steps


def _trainers(cfg=None):
    tcfg = CNNConfig().tiny()
    model = MediumCNN(tcfg)
    cfg_ppo = PPOConfig(device="cpu", epochs=2, minibatch_size=4, seed=7)
    return PPOTrainer(model=model, config=cfg_ppo)


def test_rollout_and_update_smoke():
    trainer = _trainers()
    obs_steps = _obs(t=3, B=2)
    legality_steps = [Legality(resources=torch.tensor([200.0, 20.0])) for _ in range(3)]

    terminal = torch.tensor([10.0, 20.0])
    rollout = trainer.build_rollout(
        obs_steps, legality_steps=legality_steps, terminal_rewards=terminal
    )
    assert rollout.T == 3
    assert rollout.B == 2
    assert rollout.N == 6
    assert rollout.rewards[-1][0].item() == 10.0
    assert rollout.rewards[0][0].item() == 0.0

    diagnostics = trainer.update(rollout)
    assert diagnostics["n_minibatches"] > 0
    assert diagnostics["loss"] != 0.0 or diagnostics["policy_loss"] != 0.0
    assert diagnostics["entropy"] >= 0.0


def test_schema_version_mismatch_hard_error():
    try:
        ObservationBatch(
            planes=torch.rand(2, schema.C_SPATIAL, 4, 5),
            scalars=torch.rand(2, schema.N_SCALARS),
            schema_version=99,
        )
        assert False, "expected ValueError"
    except ValueError:
        pass


def test_sample_actions_skip_has_no_target_and_finite_logprob():
    trainer = _trainers()
    obs = _obs(t=1, B=2)[0]
    legality = Legality(resources=torch.tensor([100.0, 100.0]))
    cmds, cells, log_probs, values = trainer.sample_actions(
        obs.planes, obs.scalars, legality=legality
    )
    for b in range(2):
        cmd = int(cmds[b].item())
        assert 0 <= cmd < schema.ACTION_COUNT
        if cmd == schema.ACTION_SKIP:
            assert int(cells[b].item()) == -1
        else:
            assert 0 <= int(cells[b].item()) < obs.planes.shape[2] * obs.planes.shape[3]
        assert torch.isfinite(log_probs[b])
        assert torch.isfinite(values[b])


def test_sample_respects_demolish_target_cells():
    """When demolish is sampled, only wall/tower cells may be targeted."""
    trainer = _trainers()
    obs = _obs(t=1, B=1)[0]
    # Build planes whose ONLY demolishable cells are the wall (1,1) and tower (2,2)
    planes = torch.zeros_like(obs.planes)
    planes[:, schema.Z_WALL, 1, 1] = 1.0
    planes[:, schema.Z_TOWER, 2, 2] = 1.0
    scalars = obs.scalars
    legality = Legality(resources=torch.tensor([100.0]))
    # Force demolish by masking everything else out
    forced = legality.cmd_mask(planes)
    forced[:, :] = False
    forced[:, schema.ACTION_DEMOLISH] = True
    legality = Legality(cmd_legality=forced, resources=torch.tensor([100.0]))
    cmds, cells, log_probs, values = trainer.sample_actions(planes, scalars, legality=legality)
    assert int(cmds[0].item()) == schema.ACTION_DEMOLISH
    H, W = planes.shape[2], planes.shape[3]
    flat = int(cells[0].item())
    y, x = flat // W, flat % W
    dem = (planes[0, schema.Z_WALL] > 0) | (planes[0, schema.Z_TOWER] > 0)
    assert bool(dem[y, x])


def test_gae_shapes():
    values = [torch.rand(3) for _ in range(4)]
    rewards = [torch.zeros(3) for _ in range(4)]
    rewards[-1] = torch.tensor([1.0, 2.0, 3.0])
    adv, ret = PPOTrainer.compute_gae(values, rewards, 0.99, 0.95)
    assert len(adv) == 4
    assert len(ret) == 4
    for i in range(4):
        assert adv[i].shape == ret[i].shape == (3,)


def test_terminal_reward_lands_on_last_step():
    trainer = _trainers()
    obs_steps = _obs(t=3, B=2)
    terminal = torch.tensor([5.0, 15.0])
    rollout = trainer.build_rollout(
        obs_steps, legality_steps=[Legality(resources=torch.tensor([100.0, 100.0])) for _ in range(3)],
        terminal_rewards=terminal,
    )
    assert rollout.rewards[-1][0].item() == 5.0
    assert rollout.rewards[-1][1].item() == 15.0
    assert rollout.rewards[0][0].item() == 0.0


def test_unmasked_sample_fallback_works():
    """build_rollout without legality steps samples unmasked (documented fallback)."""
    trainer = _trainers()
    obs_steps = _obs(t=2, B=2)
    rollout = trainer.build_rollout(obs_steps)
    assert rollout.T == 2
    assert rollout.N == 4
