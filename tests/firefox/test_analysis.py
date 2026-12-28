import os, sys, unittest
sys.path.insert(0, os.path.dirname(__file__))
import analysis as A


def sample(t, abs_, **kw):
    v = {'v': 1, 'src': '/api/recordings/open/x/snapshot.mp4?frags=3', 'ct': 0, 'dur': 50, 'abs': abs_, 'paused': False,
         'ended': False, 'seeking': False, 'ready': 4, 'err': None}
    v.update(kw)
    return {'t': t, 'playing': True, 'video': v}


def run(start_t, start_abs, seconds, step=100):
    return [sample(start_t + i * step, start_abs + i * step) for i in range(int(seconds * 1000 / step) + 1)]


class Jumps(unittest.TestCase):
    def test_steady_playback_has_no_jump(self):
        self.assertEqual(A.detect_jumps(run(0, 1_000_000, 5), []), [])

    def test_back_jump_without_cause_is_unexplained(self):
        s = run(0, 1_000_000, 2) + run(2100, 1_000_000 + 2100 - 20000, 2)
        jumps = A.detect_jumps(s, [])
        self.assertEqual(len(jumps), 1)
        self.assertEqual((jumps[0]['direction'], jumps[0]['explained']), ('back', False))
        self.assertAlmostEqual(jumps[0]['seconds'], -20.0, places=1)

    def test_jump_after_seek_is_explained(self):
        s = run(0, 1_000_000, 2) + run(2100, 1_000_000 + 2100 + 30000, 2)
        jumps = A.detect_jumps(s, [{'t': 2050, 'kind': 'seekToTime'}])
        self.assertEqual((jumps[0]['direction'], jumps[0]['explained'], jumps[0]['causes']), ('forward', True, ['seekToTime']))

    def test_pause_and_gaps_are_ignored(self):
        s = run(0, 1_000_000, 1) + [dict(x, video=dict(x['video'], paused=True)) for x in run(1100, 1_000_000 + 5000, 1)] + run(3000, 1_000_000 + 9000, 1)
        self.assertEqual(A.detect_jumps(s, []), [])

    def test_slow_progress_is_a_stall_not_a_jump(self):
        s = run(0, 1_000_000, 1) + run(1100, 1_000_000 + 1000, 1)
        self.assertEqual(A.detect_jumps(s, []), [])


class Stalls(unittest.TestCase):
    def test_a_pause_in_progress_is_found(self):
        a = run(0, 1_000_000, 2)
        stuck = [sample(2100 + i * 100, a[-1]['video']['abs']) for i in range(15)]
        b = run(3600, a[-1]['video']['abs'] + 100, 1)
        found = A.stalls(a + stuck + b)
        self.assertEqual(len(found), 1)
        self.assertTrue(1300 <= found[0]['ms'] <= 1700, found)

    def test_steady_playback_has_none(self):
        self.assertEqual(A.stalls(run(0, 1_000_000, 5)), [])


class Settle(unittest.TestCase):
    def test_lands_on_target(self):
        s = [sample(i * 100, 5_000_000 + i * 100, seeking=i < 3) for i in range(60)]
        t = A.settle_time(s, 0, 5_000_000)
        self.assertTrue(t is not None and t <= 400, t)

    def test_lands_in_the_wrong_place(self):
        s = [sample(i * 100, 5_000_000 - 20000 + i * 100) for i in range(160)]
        self.assertIsNone(A.settle_time(s, 0, 5_000_000))


def frame(t, n, **kw):
    f = {'t': t, 'n': n, 'v': 1, 'abs': 1_000_000 + (n or 0) * 1000 / 15, 'paused': False, 'ended': False, 'seeking': False, 'src': '/x'}
    f.update(kw)
    return f


class Frames(unittest.TestCase):
    def test_steady_footage_has_no_jump(self):
        frames = [frame(i * 250, int(i * 250 * 15 / 1000)) for i in range(40)]
        self.assertEqual(A.frame_jumps(frames, []), [])

    def test_repeated_footage_is_found_even_when_the_timestamps_agree(self):
        frames = [frame(i * 250, int(i * 250 * 15 / 1000)) for i in range(20)]
        frames += [frame(5000 + i * 250, int(i * 250 * 15 / 1000) + 10, abs=1_000_000 + (5000 + i * 250)) for i in range(20)]
        jumps = A.frame_jumps(frames, [])
        self.assertEqual(len(jumps), 1)
        self.assertEqual((jumps[0]['direction'], jumps[0]['explained']), ('back', False))

    def test_skipped_second_after_a_source_change_is_explained_but_found(self):
        frames = [frame(i * 250, int(i * 250 * 15 / 1000)) for i in range(20)]
        frames += [frame(5000 + i * 250, int((5000 + i * 250) * 15 / 1000) + 15) for i in range(20)]
        jumps = A.frame_jumps(frames, [{'t': 4900, 'kind': 'SET src'}])
        self.assertEqual(len(jumps), 1)
        self.assertTrue(jumps[0]['explained'])
        self.assertAlmostEqual(jumps[0]['seconds'], 1.0, places=1)

    def test_frames_that_could_not_be_read_are_left_out(self):
        frames = [frame(i * 250, None) for i in range(10)]
        self.assertEqual(A.frame_jumps(frames, []), [])
        self.assertIsNone(A.content_offset_spread(frames))

    def test_offset_spread(self):
        frames = [frame(0, 0), frame(250, 4, abs=1_000_000 + 4 * 1000 / 15 + 1500)]
        self.assertAlmostEqual(A.content_offset_spread(frames), 1500, places=0)


class Coverage(unittest.TestCase):
    def snap(self, t, *segments):
        return {'t': t, 'segments': [{'camera': 'a', 'start': s, 'end': e, 'open': False, 'closing': False, 'file': 'f'} for s, e in segments]}

    def test_growing_and_replacing_is_fine(self):
        timeline = [self.snap(0, (0, 60000), (60000, 70000)), self.snap(1000, (0, 60000), (60000, 80000)),
                    self.snap(2000, (0, 60000), (60000, 62000), (61000, 120000))]
        self.assertEqual(A.coverage_lost(timeline), [])

    def test_a_piece_that_disappears_is_found(self):
        timeline = [self.snap(0, (0, 60000), (60000, 90000)), self.snap(1000, (0, 60000))]
        lost = A.coverage_lost(timeline)
        self.assertEqual(len(lost), 1)
        self.assertEqual(lost[0]['largest_piece_ms'], 30000)

    def test_small_rounding_is_tolerated(self):
        timeline = [self.snap(0, (0, 60000)), self.snap(1000, (1000, 60000))]
        self.assertEqual(A.coverage_lost(timeline), [])


class Cells(unittest.TestCase):
    @staticmethod
    def sample(t, *cells):
        return {'t': t, 'playing': True, 'cells': [None if c is None else {'src': c[0], 'abs': 0, 'n': c[1]} for c in cells]}

    def test_files_progress_and_distance(self):
        samples = [self.sample(i * 500, ('/a%d.mp4' % (i // 10), i * 5), ('/b.mp4?frags=%d' % i, i * 5 + 10)) for i in range(20)]
        result = A.judge_cells(samples, 10)
        self.assertEqual([len(c['files']) for c in result['cells']], [2, 1])
        self.assertEqual([c['ratio'] for c in result['cells']], [1.0, 1.0])
        self.assertEqual((result['apart_s'], result['compared']), (1.0, 20))

    def test_a_cell_that_goes_back_or_away(self):
        samples = [self.sample(0, ('/a', 0), ('/b', 0)), self.sample(500, ('/a', 30), None), self.sample(3000, ('/a', 10), ('/b', 30))]
        a, b = A.judge_cells(samples, 10)['cells']
        self.assertEqual((a['back_s'], a['longest_gap_ms']), (2.0, 2500))
        self.assertEqual((b['back_s'], b['longest_gap_ms']), (0.0, 3000))
        self.assertEqual(A.judge_cells([], 10), {'cells': [], 'apart_s': 0, 'compared': 0})


if __name__ == '__main__':
    unittest.main()
