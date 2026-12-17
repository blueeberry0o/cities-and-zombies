"""CNN shapes and parameter count."""

import torch

import ml.schema as schema
from ml.model import CNNConfig, MediumCNN


def test_default_config_is_around_20m():
    cfg = CNNConfig()
    m = MediumCNN(cfg)
    n = m.num_params()
    assert 18e6 < n < 22e6, f"default model params {n:.2f}M outside [18,22]M"


def test_tiny_forward_shapes():
    cfg = CNNConfig().tiny()
    m = MediumCNN(cfg)
    B = 2
    planes = torch.rand(B, cfg.in_ch, cfg.grid_h, cfg.grid_w)
    scalars = torch.rand(B, cfg.scalar_ch)
    plane_logits, cmd_logits, value = m(planes, scalars)
    assert plane_logits.shape == (B, cfg.grid_h, cfg.grid_w)
    assert cmd_logits.shape == (B, cfg.num_actions)
    assert value.shape == (B, 1)


import pytest


@pytest.mark.slow
def test_full_res_default_forward_one_batch():
    """Full-res config forwards a single env — slow but bounded (CPU)."""
    cfg = CNNConfig()
    m = MediumCNN(cfg)
    m.eval()
    with torch.no_grad():
        planes = torch.rand(1, cfg.in_ch, cfg.grid_h, cfg.grid_w)
        scalars = torch.rand(1, cfg.scalar_ch)
        plane_logits, cmd_logits, value = m(planes, scalars)
    assert plane_logits.shape == (1, cfg.grid_h, cfg.grid_w)
    assert cmd_logits.shape == (1, schema.ACTION_COUNT)
    assert value.shape == (1, 1)


def test_num_params_matches_parameters():
    cfg = CNNConfig().tiny()
    m = MediumCNN(cfg)
    total = sum(p.numel() for p in m.parameters())
    assert m.num_params() == total


def test_input_validation():
    cfg = CNNConfig().tiny()
    m = MediumCNN(cfg)
    with torch.no_grad():
        try:
            m(torch.rand(2, 3, cfg.grid_h, cfg.grid_w), torch.rand(2, cfg.scalar_ch))
            assert False, "expected ValueError"
        except ValueError:
            pass
